#!/usr/bin/env python3
"""WSGI front for f2f on a shared host.

The host runs this module (Passenger, mod_wsgi, or anything that calls
``application``). Loading the module starts ``f2f-server`` when it is down.
Each request checks again, then forwards the HTTP call. The Go process
listens on a private Unix socket. Loopback is
a bogon, so the wrapper sends the visitor address in ``X-F2F-Client-IP``
together with ``F2F_PROXY_TOKEN``. The server accepts that pair only from
the local socket.

The token is created in ``$F2F_HOME/proxy.token`` (mode 0600) when it is not
already in the environment. It is never written to the log.
"""

import fcntl
import http.client
import ipaddress
import json
import os
import re
import secrets
import signal
import socket
import subprocess
import threading
import time
import urllib.parse

# RFC1918. A shared host's own reverse proxy uses one of these, or loopback.
# A visitor on CGNAT is not treated as that proxy.
_HOST_PROXY_NETS = (
    ipaddress.ip_network("10.0.0.0/8"),
    ipaddress.ip_network("172.16.0.0/12"),
    ipaddress.ip_network("192.168.0.0/16"),
)

# Headers the WSGI client must not be able to smuggle to the Go process.
_DROP_REQUEST_HEADERS = {
    "connection",
    "keep-alive",
    "proxy-authenticate",
    "proxy-authorization",
    "te",
    "trailers",
    "transfer-encoding",
    "upgrade",
    "host",
    "x-f2f-proxy-token",
    "x-f2f-client-ip",
    "x-forwarded-for",
    "x-real-ip",
}

_DROP_RESPONSE_HEADERS = {
    "connection",
    "keep-alive",
    "proxy-authenticate",
    "proxy-authorization",
    "te",
    "trailers",
    "transfer-encoding",
    "upgrade",
    # Internal health-probe signal; it is not public API metadata.
    "x-f2f-proxy",
}

_THREAD_LOCK = threading.Lock()
_RESTARTED_FOR_TOKEN = False
_LOCAL_VISITOR_WARNED = False


def account_home():
    """Return the account home, and set ``HOME`` when the WSGI host omitted it.

    The JSON config expands ``$HOME``. The child process must see the same
    value the wrapper used, or it listens on a different socket.
    """
    home = os.environ.get("HOME", "").strip()
    if home:
        return home
    try:
        import pwd

        home = pwd.getpwuid(os.getuid()).pw_dir
    except (ImportError, KeyError):
        home = ""
    if home:
        os.environ["HOME"] = home
    return home


class Settings:
    """Paths and limits for one account. Read from the environment on each use."""

    def __init__(self):
        home = account_home()
        self.app_dir = os.path.abspath(expand_path(os.environ.get("F2F_HOME", os.path.join(home, "f2f"))))
        self.binary = os.path.abspath(expand_path(os.environ.get("F2F_BIN", os.path.join(self.app_dir, "f2f-server"))))
        self.config = os.path.abspath(expand_path(os.environ.get("F2F_CONFIG", os.path.join(self.app_dir, "f2f-hosted-server.json"))))
        self.log_path = os.path.abspath(expand_path(os.environ.get("F2F_LOG", os.path.join(self.app_dir, "f2f.log"))))
        self.db = os.path.join(self.app_dir, "f2f.db")
        self.lock_path = os.path.join(self.app_dir, "f2f.lock")
        self.token_path = os.path.join(self.app_dir, "proxy.token")
        self.token = ""
        self.listen = "unix:" + os.path.join(self.app_dir, "f2f.sock")
        # 8 minutes covers an expert generation. The cap is 10 minutes.
        self.timeout = _bounded_int("F2F_PROXY_TIMEOUT", 480, 5, 600)
        self.start_timeout = _bounded_int("F2F_START_TIMEOUT", 20, 2, 120)
        self.max_body = _bounded_int("F2F_MAX_BODY", 32 * 1024 * 1024, 1024, 64 * 1024 * 1024)


class ProxyError(Exception):
    """A failure the visitor can see as a short gateway error."""

    def __init__(self, status, message):
        super().__init__(message)
        self.status = status
        self.message = message


def _bounded_int(name, default, low, high):
    """Return an environment integer clamped to [low, high]."""
    try:
        value = int(os.environ.get(name, str(default)))
    except ValueError:
        value = default
    return max(low, min(high, value))


def expand_env(value):
    """Replace ``$VAR`` and ``${VAR}`` the way Go's ``os.ExpandEnv`` does.

    An unknown name becomes empty and ``$$`` stays a single dollar, so the
    wrapper and ``f2f-server`` resolve the same socket path.
    """
    out = []
    index = 0
    while index < len(value):
        if value[index] != "$":
            out.append(value[index])
            index += 1
            continue
        if index + 1 < len(value) and value[index + 1] == "$":
            out.append("$")
            index += 2
            continue
        if index + 1 < len(value) and value[index + 1] == "{":
            end = value.find("}", index + 2)
            if end < 0:
                out.append(value[index:])
                break
            out.append(os.environ.get(value[index + 2:end], ""))
            index = end + 1
            continue
        match = re.match(r"[A-Za-z_][A-Za-z0-9_]*", value[index + 1:])
        if not match:
            out.append("$")
            index += 1
            continue
        out.append(os.environ.get(match.group(0), ""))
        index += 1 + len(match.group(0))
    return "".join(out)


def expand_path(value):
    """Expand environment variables and a leading ``~`` in a config path."""
    value = expand_env(str(value))
    prefix = ""
    rest = value
    if value.startswith("unix:"):
        prefix = "unix:"
        rest = value[5:]
    return prefix + os.path.expanduser(rest)


def write_wrapper_pid(st):
    """Record this WSGI pid so f2f-server can read the front without scanning /proc.

    The file stays mode 0600 in the application directory. A write failure is
    ignored: the server can still recognise its Passenger parent.
    """
    try:
        os.makedirs(st.app_dir, mode=0o711, exist_ok=True)
        path = os.path.join(st.app_dir, "wrapper.pid")
        fd = os.open(path, os.O_CREAT | os.O_WRONLY | os.O_TRUNC, 0o600)
        try:
            os.write(fd, str(os.getpid()).encode("ascii"))
        finally:
            os.close(fd)
        os.chmod(path, 0o600)
    except OSError:
        pass


def log_line(message):
    """Append one line to the server log. Failures here are ignored."""
    try:
        path = Settings().log_path
        os.makedirs(os.path.dirname(path), mode=0o700, exist_ok=True)
        with open(path, "a", encoding="utf-8") as handle:
            handle.write(time.strftime("%Y-%m-%d %H:%M:%S ") + message + "\n")
        os.chmod(path, 0o600)
    except OSError:
        pass


def _read_token(path):
    """Return the trimmed token file, or an empty string when it is missing."""
    try:
        with open(path, encoding="utf-8") as handle:
            return handle.read().strip()
    except OSError:
        return ""


def _write_token(path, token):
    """Store the token with mode 0600, replacing a different previous value."""
    flags = os.O_WRONLY | os.O_CREAT | os.O_TRUNC
    fd = os.open(path, flags, 0o600)
    try:
        os.write(fd, token.encode("ascii"))
    finally:
        os.close(fd)
    os.chmod(path, 0o600)


def ensure_token(st):
    """Load ``F2F_PROXY_TOKEN`` or the token file, creating the file if needed.

    The environment wins. When it is set, the file is updated so cron and the
    WSGI process start the binary with the same value.

    The directory stays mode 0711. Apache must traverse it to read
    ``Passengerfile.json`` before Python starts; mode 0700 makes Passenger
    answer with error #2. The token file itself remains mode 0600.
    """
    os.makedirs(st.app_dir, mode=0o711, exist_ok=True)
    try:
        os.chmod(st.app_dir, 0o711)
    except OSError:
        pass
    env_token = os.environ.get("F2F_PROXY_TOKEN", "").strip()
    if env_token:
        if _read_token(st.token_path) != env_token:
            _write_token(st.token_path, env_token)
        st.token = env_token
        return
    current = _read_token(st.token_path)
    if current:
        st.token = current
        return
    token = secrets.token_hex(32)
    try:
        fd = os.open(st.token_path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    except FileExistsError:
        current = _read_token(st.token_path)
        if not current:
            raise ProxyError("503 Service Unavailable", "Jeton proxy illisible.")
        st.token = current
        return
    try:
        os.write(fd, token.encode("ascii"))
    finally:
        os.close(fd)
    st.token = token


def read_listen(st):
    """Read ``listen`` from the JSON config and expand ``$HOME`` and ``~``."""
    try:
        with open(st.config, encoding="utf-8") as handle:
            data = json.load(handle)
    except (OSError, json.JSONDecodeError) as exc:
        raise ProxyError("503 Service Unavailable", "Configuration f2f illisible.") from exc
    listen = expand_path(str(data.get("listen") or st.listen))
    st.listen = listen
    db_override = os.environ.get("F2F_DB", "").strip()
    st.db = expand_path(db_override or str(data.get("db") or st.db))
    return listen


def reload_in_progress(st):
    """Report whether an admin reload owns the backend transition.

    The Go command uses the absolute config path when one is supplied, and the
    database path otherwise. Check both forms so wrapper and CLI always agree.
    """
    config = getattr(st, "config", "")
    db = getattr(st, "db", "")
    markers = []
    if config:
        markers.append(config + ".reload")
    if db:
        markers.append(db + ".reload")
    return any(os.path.exists(path) for path in markers)


def describe_backend(listen):
    """Return ``("unix", path)`` or ``("tcp", host, port)`` for a local backend.

    The wrapper refuses a public address: the proxy token must not be sent
    anywhere but to the local f2f process. An all-interfaces listen is also
    refused, because the server itself will not start with a token in that case.
    """
    if listen.startswith("unix:"):
        path = listen[5:]
        if not path:
            raise ProxyError("503 Service Unavailable", "Le champ listen unix: n'a pas de chemin.")
        return ("unix", path)
    if listen.startswith("["):
        host, sep, port = listen[1:].rpartition("]:")
    else:
        host, sep, port = listen.rpartition(":")
    if sep == "" or not port.isdigit():
        raise ProxyError("503 Service Unavailable", "Adresse d'écoute illisible.")
    if host in ("", "0.0.0.0", "::"):
        raise ProxyError(
            "503 Service Unavailable",
            "Avec le jeton proxy, listen doit être une socket unix ou 127.0.0.1, pas toutes les interfaces.",
        )
    try:
        if not ipaddress.ip_address(host).is_loopback:
            raise ProxyError("503 Service Unavailable", "Le wrapper ne contacte qu'une socket locale.")
    except ValueError as exc:
        raise ProxyError("503 Service Unavailable", "Adresse d'écoute illisible.") from exc
    return ("tcp", host, int(port))


class _UnixHTTPConnection(http.client.HTTPConnection):
    """HTTP connection over a Unix socket. The Host header stays ``localhost``."""

    def __init__(self, path, timeout):
        super().__init__("localhost", timeout=timeout)
        self._unix_path = path

    def connect(self):
        sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        sock.settimeout(self.timeout)
        sock.connect(self._unix_path)
        self.sock = sock


def open_backend(st, timeout):
    """Open an HTTP connection to the configured local backend."""
    kind = describe_backend(st.listen)
    if kind[0] == "unix":
        return _UnixHTTPConnection(kind[1], timeout)
    return http.client.HTTPConnection(kind[1], kind[2], timeout=timeout)


def can_connect(st):
    """Report whether the backend socket accepts a connection.

    One failed probe is retried: a single slow accept must not look like a
    dead server and start a second f2f-server.
    """
    if _probe_backend(st):
        return True
    time.sleep(0.2)
    return _probe_backend(st)


def _probe_backend(st):
    """Try one local connection to the backend. A failure returns false."""
    try:
        kind = describe_backend(st.listen)
    except ProxyError:
        return False
    sock = None
    try:
        if kind[0] == "unix":
            sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            sock.settimeout(0.4)
            sock.connect(kind[1])
        else:
            sock = socket.create_connection((kind[1], kind[2]), 0.4)
        return True
    except OSError:
        return False
    finally:
        if sock is not None:
            sock.close()


def token_accepted(st):
    """Probe ``/health``. A matching token sets ``X-F2F-Proxy`` even if the probe address is blocked."""
    conn = None
    try:
        conn = open_backend(st, 3)
        conn.request(
            "GET",
            "/health",
            headers={
                "X-F2F-Proxy-Token": st.token,
                "X-F2F-Client-IP": "203.0.113.50",
                "Connection": "close",
            },
        )
        resp = conn.getresponse()
        resp.read()
        return resp.getheader("X-F2F-Proxy") == "accepted"
    except OSError:
        return False
    finally:
        if conn is not None:
            conn.close()


def _reap_children():
    """Collect zombies left by a backend this worker started earlier."""
    try:
        while True:
            pid, _status = os.waitpid(-1, os.WNOHANG)
            if pid == 0:
                return
    except ChildProcessError:
        return


def process_runs_binary(proc, binary):
    """Report whether ``proc`` is this account running ``binary``.

    ``/proc/<pid>/exe`` is the file the kernel loaded. A server started by
    hand as ``./f2f-server`` has a different argv[0] but the same executable.
    Matching only argv[0] left that process on the socket, without the proxy
    token, and every later probe failed.
    """
    want = os.path.realpath(binary)
    try:
        if os.stat(proc).st_uid != os.getuid():
            return False
        link = os.readlink(os.path.join(proc, "exe"))
    except OSError:
        return False
    if link.endswith(" (deleted)"):
        link = link[: -len(" (deleted)")]
    return os.path.realpath(link) == want


def pids_for(binary):
    """Return pids of this account that are executing ``binary``."""
    found = []
    try:
        names = os.listdir("/proc")
    except OSError:
        return found
    for name in names:
        if not name.isdigit():
            continue
        if process_runs_binary(os.path.join("/proc", name), binary):
            found.append(int(name))
    return found


def stop_server(st):
    """Stop every process of this account that is running the configured binary.

    A hand-started server holds the listen socket and has no proxy token.
    The wrapper must replace it, or the token probe keeps failing. An admin
    reload owns the transition and must never be interrupted by this fallback.
    """
    if reload_in_progress(st):
        log_line("reload in progress; refusing to stop backend processes")
        return
    pids = pids_for(st.binary)
    if not pids:
        log_line("token rejected, but no f2f-server process of this account was found")
        return
    log_line("stopping f2f-server pids " + " ".join(str(pid) for pid in pids))
    for pid in pids:
        if reload_in_progress(st):
            log_line("reload started; stopping further backend kills")
            return
        try:
            os.kill(pid, signal.SIGTERM)
        except OSError:
            pass
    deadline = time.time() + 5
    while time.time() < deadline and pids_for(st.binary):
        if reload_in_progress(st):
            log_line("reload started; skipping forced backend kill")
            return
        time.sleep(0.1)
    for pid in pids_for(st.binary):
        if reload_in_progress(st):
            log_line("reload started; skipping forced backend kill")
            return
        try:
            os.kill(pid, signal.SIGKILL)
        except OSError:
            pass


def spawn_server(st):
    """Start f2f-server detached from the WSGI worker.

    ``start_new_session`` alone leaves the server as a child of Passenger.
    A double fork reparents it, so a host that kills the worker's children
    does not take the backend down with them. The lock file stays in this
    process: the grandchild closes every descriptor it inherited.
    """
    if reload_in_progress(st):
        raise ProxyError("503 Service Unavailable", "Rechargement du serveur en cours.")
    if not os.path.isfile(st.binary) or not os.access(st.binary, os.X_OK):
        raise ProxyError("503 Service Unavailable", "Binaire f2f-server absent ou non exécutable.")
    os.makedirs(st.app_dir, mode=0o711, exist_ok=True)
    _reap_children()
    if reload_in_progress(st):
        raise ProxyError("503 Service Unavailable", "Rechargement du serveur en cours.")
    log_handle = open(st.log_path, "ab")
    try:
        os.chmod(st.log_path, 0o600)
        env = os.environ.copy()
        env["F2F_PROXY_TOKEN"] = st.token
        _detach_server(st, log_handle, env)
    finally:
        log_handle.close()
    log_line("starting " + st.binary)
    deadline = time.time() + st.start_timeout
    while time.time() < deadline:
        if can_connect(st):
            return
        time.sleep(0.2)
    raise ProxyError("502 Bad Gateway", "f2f-server ne répond pas. Voir le journal à côté du binaire.")


def _detach_server(st, log_handle, env):
    """Fork twice and exec f2f-server in the grandchild.

    The intermediate child exits at once. The grandchild calls ``setsid``,
    closes inherited descriptors, and replaces itself with the server. If
    ``fork`` is refused, the server is started as a direct child instead.
    """
    try:
        pid = os.fork()
    except OSError:
        subprocess.Popen(
            [st.binary, "-config", st.config],
            cwd=st.app_dir,
            stdin=subprocess.DEVNULL,
            stdout=log_handle,
            stderr=subprocess.STDOUT,
            env=env,
            start_new_session=True,
            close_fds=True,
        )
        return
    if pid > 0:
        os.waitpid(pid, 0)
        return
    try:
        os.setsid()
        pid2 = os.fork()
        if pid2 > 0:
            os._exit(0)
        _exec_server(st, log_handle, env)
    except Exception:
        os._exit(127)
    os._exit(127)


def _exec_server(st, log_handle, env):
    """Replace this grandchild with f2f-server, keeping only the log output."""
    devnull = os.open(os.devnull, os.O_RDONLY)
    os.dup2(devnull, 0)
    os.dup2(log_handle.fileno(), 1)
    os.dup2(log_handle.fileno(), 2)
    _close_fds_except((0, 1, 2))
    os.chdir(st.app_dir)
    os.execve(st.binary, [st.binary, "-config", st.config], env)


def _close_fds_except(keep):
    """Close every descriptor except the ones the server still needs.

    The wrapper lock is one of those inherited descriptors. Leaving it open
    would keep ``ensure_server`` blocked for the life of f2f-server.
    """
    kept = set(keep)
    try:
        names = os.listdir("/proc/self/fd")
    except OSError:
        names = []
    for name in names:
        if not name.isdigit():
            continue
        fd = int(name)
        if fd in kept:
            continue
        try:
            os.close(fd)
        except OSError:
            pass


def ensure_server(restart_on_token_failure=False, st=None):
    """Start the backend when it is down, and optionally restart it once if it ignores the token.

    Cron calls this without the restart: a healthy process is left alone.
    A web request may restart once, so an old process started without the
    token is replaced. A second failure becomes a 502 instead of a loop.
    When ``st`` is supplied, the caller reuses the same settings snapshot for
    the proxied request instead of reading the configuration again.
    """
    global _RESTARTED_FOR_TOKEN
    if st is None:
        st = Settings()
    write_wrapper_pid(st)
    with _THREAD_LOCK:
        read_listen(st)
        if reload_in_progress(st):
            raise ProxyError("503 Service Unavailable", "Rechargement du serveur en cours.")
        ensure_token(st)
        # Reject a public listen before starting the process, so the token
        # is never sent anywhere but the local socket.
        describe_backend(st.listen)
        lock_handle = open(st.lock_path, "a")
        try:
            fcntl.flock(lock_handle, fcntl.LOCK_EX)
            if not can_connect(st):
                if reload_in_progress(st):
                    raise ProxyError("503 Service Unavailable", "Rechargement du serveur en cours.")
                spawn_server(st)
            if token_accepted(st):
                # A healthy probe ends the current restart episode. The next
                # token failure may therefore trigger one new recovery attempt.
                _RESTARTED_FOR_TOKEN = False
                return
            # Cron only starts a dead process. A running server that ignores
            # the token is replaced by the next web request, once.
            if not restart_on_token_failure:
                return
            if _RESTARTED_FOR_TOKEN:
                raise ProxyError(
                    "502 Bad Gateway",
                    "f2f-server ignore le jeton proxy. Il faut un binaire récent, démarré avec F2F_PROXY_TOKEN.",
                )
            _RESTARTED_FOR_TOKEN = True
            log_line("restarting f2f-server: proxy token was rejected")
            if reload_in_progress(st):
                raise ProxyError("503 Service Unavailable", "Rechargement du serveur en cours.")
            stop_server(st)
            if reload_in_progress(st):
                raise ProxyError("503 Service Unavailable", "Rechargement du serveur en cours.")
            spawn_server(st)
            if token_accepted(st):
                _RESTARTED_FOR_TOKEN = False
                return
            raise ProxyError(
                "502 Bad Gateway",
                "f2f-server ignore le jeton proxy. Il faut un binaire récent, démarré avec F2F_PROXY_TOKEN.",
            )
        finally:
            lock_handle.close()


def parse_ip(value):
    """Return a normalized IP, or an empty string. IPv4-mapped IPv6 becomes IPv4."""
    text = (value or "").strip()
    if not text:
        return ""
    try:
        addr = ipaddress.ip_address(text)
    except ValueError:
        return ""
    mapped = getattr(addr, "ipv4_mapped", None)
    if mapped is not None:
        addr = mapped
    return str(addr)


def _is_host_proxy(ip_text):
    """Report whether this address is the host's own proxy rather than a visitor."""
    try:
        addr = ipaddress.ip_address(ip_text)
    except ValueError:
        return False
    if addr.is_loopback:
        return True
    return any(addr in net for net in _HOST_PROXY_NETS)


def client_address(environ):
    """Choose the visitor address to hand to f2f.

    ``REMOTE_ADDR`` is used when it is already a visitor address, because the
    client cannot forge it. When the WSGI peer is the host's local proxy, the
    last ``X-Forwarded-For`` entry is the one that proxy appended. Entries to
    the left are ignored so a visitor cannot pick the address.
    """
    global _LOCAL_VISITOR_WARNED
    remote = parse_ip(environ.get("REMOTE_ADDR"))
    chosen = remote
    if remote and _is_host_proxy(remote):
        forwarded = [parse_ip(part) for part in (environ.get("HTTP_X_FORWARDED_FOR") or "").split(",")]
        forwarded = [item for item in forwarded if item]
        if forwarded:
            chosen = forwarded[-1]
        else:
            real = parse_ip(environ.get("HTTP_X_REAL_IP"))
            if real:
                chosen = real
    if not chosen:
        return ""
    if _is_host_proxy(chosen) and not _LOCAL_VISITOR_WARNED:
        _LOCAL_VISITOR_WARNED = True
        log_line("visitor address is still a local proxy; the host did not provide a public client IP")
    return chosen


def read_body(environ, limit):
    """Read a bounded request body without ambiguous HTTP framing.

    A missing length is accepted only for methods that normally have no body.
    Transfer-encoded requests are refused rather than silently losing their
    body, and a short read is rejected instead of forwarding a truncated body.
    This avoids both blocking on a GET and hiding request-framing errors.
    """
    method = (environ.get("REQUEST_METHOD") or "GET").upper()
    if environ.get("HTTP_TRANSFER_ENCODING"):
        raise ProxyError("400 Bad Request", "Transfer-Encoding non pris en charge.")

    raw_length = environ.get("CONTENT_LENGTH")
    if raw_length is None or str(raw_length) == "":
        if method in {"POST", "PUT", "PATCH", "DELETE"}:
            raise ProxyError("411 Length Required", "Content-Length requis pour ce corps.")
        return b""
    try:
        length = int(raw_length)
    except (TypeError, ValueError) as exc:
        raise ProxyError("400 Bad Request", "Content-Length illisible.") from exc
    if length < 0:
        raise ProxyError("400 Bad Request", "Content-Length invalide.")
    if length > limit:
        raise ProxyError("413 Payload Too Large", "Requête trop volumineuse.")
    if length == 0:
        return b""

    stream = environ.get("wsgi.input")
    if stream is None:
        raise ProxyError("400 Bad Request", "Corps de requête illisible.")
    body = stream.read(length)
    if body is None or len(body) != length:
        raise ProxyError("400 Bad Request", "Corps de requête incomplet.")
    return body


def request_headers(environ, visitor, token, body_length):
    """Copy visitor headers, then set the proxy identity. Client-supplied proxy headers are dropped."""
    headers = {}
    copied = 0
    for key, value in environ.items():
        if not key.startswith("HTTP_") or not _safe_header(value):
            continue
        name = key[5:].replace("_", "-").lower()
        if name in _DROP_REQUEST_HEADERS:
            continue
        headers[name] = value
        copied += 1
        if copied >= 100:
            break
    content_type = environ.get("CONTENT_TYPE")
    if _safe_header(content_type):
        headers["content-type"] = content_type
    if body_length > 0:
        headers["content-length"] = str(body_length)
    headers["x-f2f-proxy-token"] = token
    headers["x-f2f-client-ip"] = visitor
    headers["connection"] = "close"
    return headers


def _safe_header(value):
    """Reject values that could split an HTTP header."""
    return isinstance(value, str) and value != "" and "\r" not in value and "\n" not in value and len(value) <= 8192


def request_target(environ):
    """Build the path and query forwarded to f2f. ``PATH_INFO`` is already decoded by WSGI."""
    path = environ.get("PATH_INFO") or "/"
    if not path.startswith("/"):
        path = "/" + path
    path = urllib.parse.quote(path, safe="/%:@!$&'()*+,;=-._~")
    query = environ.get("QUERY_STRING") or ""
    target = path + ("?" + query if query else "")
    if len(target) > 16384:
        raise ProxyError("414 URI Too Long", "Requête trop longue.")
    return target


def fail(start_response, status, message):
    """Return a short plain-text WSGI response."""
    body = message.encode("utf-8")
    start_response(status, [
        ("Content-Type", "text/plain; charset=utf-8"),
        ("Content-Length", str(len(body))),
        ("Cache-Control", "no-store"),
    ])
    return [body]


def _response_iter(resp, conn):
    """Yield the upstream body and always close the socket."""
    try:
        while True:
            chunk = resp.read(16384)
            if not chunk:
                break
            yield chunk
    finally:
        conn.close()


def application(environ, start_response):
    """WSGI entry point. Starts the backend when needed, then proxies one request."""
    try:
        st = Settings()
        ensure_server(restart_on_token_failure=True, st=st)
        visitor = client_address(environ)
        if not visitor:
            return fail(start_response, "400 Bad Request", "Adresse client illisible.")
        body = read_body(environ, st.max_body)
        target = request_target(environ)
        headers = request_headers(environ, visitor, st.token, len(body))
        method = environ.get("REQUEST_METHOD") or "GET"
        if method not in {"GET", "HEAD", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"}:
            raise ProxyError("405 Method Not Allowed", "Méthode refusée.")
        conn = None
        try:
            conn = open_backend(st, st.timeout)
            conn.request(method, target, body=body if body else None, headers=headers)
            resp = conn.getresponse()
        except (OSError, http.client.HTTPException, ValueError) as exc:
            if conn is not None:
                try:
                    conn.close()
                except OSError:
                    pass
            raise ProxyError("502 Bad Gateway", "Erreur de connexion vers f2f-server.") from exc
        status = "%s %s" % (resp.status, resp.reason or "OK")
        response_headers = []
        for key, value in resp.getheaders():
            if key.lower() in _DROP_RESPONSE_HEADERS:
                continue
            response_headers.append((key, value))
        start_response(status, response_headers)
        return _response_iter(resp, conn)
    except ProxyError as exc:
        log_line("gateway: " + exc.message)
        return fail(start_response, exc.status, exc.message)
    except OSError as exc:
        log_line("gateway: " + str(exc))
        return fail(start_response, "502 Bad Gateway", "Erreur de connexion vers f2f-server.")


def ensure_server_on_load():
    """Start f2f-server when this module is imported.

    Passenger and mod_wsgi import the module as the application starts and
    call ``application`` only for a later request. A failure is written to
    the log and does not abort the import, so the process still publishes
    ``application`` and the next request tries ``ensure_server`` again.
    The same lock and listen checks apply as on a request.
    """
    try:
        ensure_server()
    except ProxyError as exc:
        log_line("gateway: " + exc.message)
    except OSError as exc:
        log_line("gateway: " + str(exc))


ensure_server_on_load()
