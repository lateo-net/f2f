#!/usr/bin/env python3
"""Isolated unit tests for the WSGI wrapper's request and recovery logic."""

import http.client
import io
import os
import tempfile
import types
import unittest
from unittest import mock


WRAPPER_PATH = os.path.join(os.path.dirname(__file__), "wrapper_wsgi.py")


def load_wrapper():
    """Load the wrapper without its import-time backend startup.

    The production module starts f2f-server when imported. Unit tests only need
    its pure request and recovery functions, so remove that final call from the
    in-memory copy and leave the deployed file untouched.
    """
    with open(WRAPPER_PATH, encoding="utf-8") as handle:
        source = handle.read()
    marker = "\nensure_server_on_load()\n"
    if source.count(marker) != 1:
        raise RuntimeError("unexpected wrapper entry point")
    source = source.replace(marker, "\n")
    module = types.ModuleType("wrapper_wsgi_under_test")
    module.__file__ = WRAPPER_PATH
    exec(compile(source, WRAPPER_PATH, "exec"), module.__dict__)
    return module


def make_settings(directory):
    """Build a settings snapshot for isolated wrapper tests."""
    return types.SimpleNamespace(
        app_dir=directory,
        lock_path=os.path.join(directory, "f2f.lock"),
        listen="unix:/tmp/unused-f2f.sock",
        token="test-token",
        binary=os.path.join(directory, "f2f-server"),
        log_path=os.path.join(directory, "f2f.log"),
        timeout=1,
        start_timeout=1,
        max_body=1024,
    )


wrapper = load_wrapper()


class WrapperRequestTests(unittest.TestCase):
    """Exercise the wrapper without starting or stopping real processes."""

    def setUp(self):
        """Reset module flags between tests."""
        wrapper._RESTARTED_FOR_TOKEN = False
        wrapper._LOCAL_VISITOR_WARNED = False

    def application_mocks(self):
        """Return patches for the application's external dependencies."""
        return mock.patch.multiple(
            wrapper,
            Settings=mock.DEFAULT,
            ensure_server=mock.DEFAULT,
            ensure_token=mock.DEFAULT,
            read_listen=mock.DEFAULT,
            client_address=mock.DEFAULT,
            read_body=mock.DEFAULT,
            request_target=mock.DEFAULT,
            request_headers=mock.DEFAULT,
            open_backend=mock.DEFAULT,
            log_line=mock.DEFAULT,
        )

    def test_successful_restart_clears_restart_guard(self):
        """A successful token probe after recovery rearms future recovery."""
        with tempfile.TemporaryDirectory() as directory:
            st = make_settings(directory)
            with mock.patch.multiple(
                wrapper,
                ensure_token=mock.DEFAULT,
                read_listen=mock.DEFAULT,
                describe_backend=mock.DEFAULT,
                can_connect=mock.DEFAULT,
                token_accepted=mock.DEFAULT,
                stop_server=mock.DEFAULT,
                spawn_server=mock.DEFAULT,
                log_line=mock.DEFAULT,
            ) as mocks:
                mocks["can_connect"].return_value = True
                mocks["token_accepted"].side_effect = [False, True]
                wrapper.ensure_server(restart_on_token_failure=True, st=st)
                self.assertFalse(wrapper._RESTARTED_FOR_TOKEN)
                mocks["stop_server"].assert_called_once_with(st)

    def test_read_body_rejects_missing_length(self):
        """A POST without a length is rejected instead of becoming empty."""
        with self.assertRaises(wrapper.ProxyError) as caught:
            wrapper.read_body({"REQUEST_METHOD": "POST"}, 1024)
        self.assertEqual(caught.exception.status, "411 Length Required")

    def test_read_body_rejects_transfer_encoding(self):
        """Chunked framing is refused rather than silently discarded."""
        environ = {
            "REQUEST_METHOD": "POST",
            "CONTENT_LENGTH": "4",
            "HTTP_TRANSFER_ENCODING": "chunked",
            "wsgi.input": io.BytesIO(b"test"),
        }
        with self.assertRaises(wrapper.ProxyError) as caught:
            wrapper.read_body(environ, 1024)
        self.assertEqual(caught.exception.status, "400 Bad Request")

    def test_read_body_rejects_short_read(self):
        """A truncated input stream is not forwarded as a valid body."""
        environ = {
            "REQUEST_METHOD": "POST",
            "CONTENT_LENGTH": "5",
            "wsgi.input": io.BytesIO(b"abc"),
        }
        with self.assertRaises(wrapper.ProxyError) as caught:
            wrapper.read_body(environ, 1024)
        self.assertEqual(caught.exception.status, "400 Bad Request")

    def test_read_body_accepts_regular_requests(self):
        """Regular bodies and bodyless GET requests keep working."""
        environ = {
            "REQUEST_METHOD": "POST",
            "CONTENT_LENGTH": "3",
            "wsgi.input": io.BytesIO(b"abc"),
        }
        self.assertEqual(wrapper.read_body(environ, 1024), b"abc")
        self.assertEqual(wrapper.read_body({"REQUEST_METHOD": "GET"}, 1024), b"")

    def test_application_converts_http_errors(self):
        """Backend HTTP exceptions become a controlled 502 response."""
        conn = mock.Mock()
        conn.request.side_effect = http.client.HTTPException("boom")
        calls = []
        with tempfile.TemporaryDirectory() as directory:
            st = make_settings(directory)
            with self.application_mocks() as mocks:
                mocks["Settings"].return_value = st
                mocks["client_address"].return_value = "8.8.8.8"
                mocks["read_body"].return_value = b""
                mocks["request_target"].return_value = "/health"
                mocks["request_headers"].return_value = {}
                mocks["open_backend"].return_value = conn
                body = wrapper.application(
                    {"REQUEST_METHOD": "GET"},
                    lambda status, headers: calls.append((status, headers)),
                )
        self.assertEqual(calls[0][0], "502 Bad Gateway")
        self.assertEqual(b"".join(body), b"Erreur de connexion vers f2f-server.")
        conn.close.assert_called_once_with()

    def test_application_reuses_settings_and_strips_internal_header(self):
        """One settings snapshot is used and internal headers stay private."""
        conn = mock.Mock()
        response = mock.Mock()
        response.status = 200
        response.reason = "OK"
        response.getheaders.return_value = [
            ("X-F2F-Proxy", "accepted"),
            ("Content-Type", "text/plain"),
            ("Content-Length", "2"),
        ]
        response.read.side_effect = [b"ok", b""]
        conn.getresponse.return_value = response
        calls = []
        with tempfile.TemporaryDirectory() as directory:
            st = make_settings(directory)
            with self.application_mocks() as mocks:
                mocks["Settings"].return_value = st
                mocks["client_address"].return_value = "8.8.8.8"
                mocks["read_body"].return_value = b""
                mocks["request_target"].return_value = "/health"
                mocks["request_headers"].return_value = {}
                mocks["open_backend"].return_value = conn
                result = wrapper.application(
                    {"REQUEST_METHOD": "GET"},
                    lambda status, headers: calls.append((status, headers)),
                )
                body = b"".join(result)
                mocks["Settings"].assert_called_once_with()
                mocks["ensure_server"].assert_called_once_with(
                    restart_on_token_failure=True, st=st
                )
                mocks["ensure_token"].assert_not_called()
                mocks["read_listen"].assert_not_called()
        self.assertEqual(body, b"ok")
        headers = dict(calls[0][1])
        self.assertNotIn("X-F2F-Proxy", headers)
        self.assertEqual(headers["Content-Type"], "text/plain")


    def test_reload_marker_blocks_backend_transition(self):
        """An admin reload prevents wrapper-driven start and stop races."""
        with tempfile.TemporaryDirectory() as directory:
            st = make_settings(directory)
            st.db = os.path.join(directory, "f2f.db")
            marker = st.db + ".reload"
            with open(marker, "w", encoding="utf-8") as handle:
                handle.write("reload\n")
            with mock.patch.multiple(
                wrapper,
                ensure_token=mock.DEFAULT,
                read_listen=mock.DEFAULT,
                describe_backend=mock.DEFAULT,
                can_connect=mock.DEFAULT,
                token_accepted=mock.DEFAULT,
                stop_server=mock.DEFAULT,
                spawn_server=mock.DEFAULT,
                log_line=mock.DEFAULT,
            ) as mocks:
                with self.assertRaises(wrapper.ProxyError):
                    wrapper.ensure_server(restart_on_token_failure=True, st=st)
                mocks["spawn_server"].assert_not_called()
                mocks["stop_server"].assert_not_called()
            with self.assertRaises(wrapper.ProxyError):
                wrapper.spawn_server(st)
            with mock.patch.object(wrapper, "pids_for", return_value=[123]), mock.patch.object(
                wrapper.os, "kill"
            ) as kill:
                wrapper.stop_server(st)
                kill.assert_not_called()


    def test_spawn_detaches_the_server_from_this_process(self):
        """A started backend is reparented, and it does not keep the wrapper lock."""
        with tempfile.TemporaryDirectory() as directory:
            st = make_settings(directory)
            sock_path = os.path.join(directory, "f2f.sock")
            ppid_path = os.path.join(directory, "ppid")
            pid_path = os.path.join(directory, "pid")
            st.listen = "unix:" + sock_path
            st.start_timeout = 4
            st.config = os.path.join(directory, "f2f-server.json")
            st.binary = os.path.join(directory, "fake-server")
            script = """#!/usr/bin/env python3
import os, socket, time
open(os.environ["F2F_TEST_PPID"], "w", encoding="utf-8").write(str(os.getppid()))
open(os.environ["F2F_TEST_PID"], "w", encoding="utf-8").write(str(os.getpid()))
sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
sock.bind(os.environ["F2F_TEST_SOCK"])
sock.listen(8)
time.sleep(8)
"""
            with open(st.binary, "w", encoding="utf-8") as handle:
                handle.write(script)
            os.chmod(st.binary, 0o700)
            os.environ["F2F_TEST_PPID"] = ppid_path
            os.environ["F2F_TEST_PID"] = pid_path
            os.environ["F2F_TEST_SOCK"] = sock_path
            lock = open(st.lock_path, "a")
            child = 0
            try:
                import fcntl
                fcntl.flock(lock, fcntl.LOCK_EX)
                wrapper.spawn_server(st)
                with open(ppid_path, encoding="utf-8") as handle:
                    parent = int(handle.read())
                with open(pid_path, encoding="utf-8") as handle:
                    child = int(handle.read())
                self.assertNotEqual(parent, os.getpid())
            finally:
                lock.close()
                # The lock must be free: the detached server closed the inherited fd.
                probe = open(st.lock_path, "a")
                try:
                    fcntl.flock(probe, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    fcntl.flock(probe, fcntl.LOCK_UN)
                finally:
                    probe.close()
                os.environ.pop("F2F_TEST_PPID", None)
                os.environ.pop("F2F_TEST_PID", None)
                os.environ.pop("F2F_TEST_SOCK", None)
                if child > 1:
                    try:
                        os.kill(child, 15)
                    except OSError:
                        pass

    def test_wrapper_pid_file_records_this_process(self):
        """The pid file lets the server sample this front without scanning /proc."""
        with tempfile.TemporaryDirectory() as directory:
            st = make_settings(directory)
            wrapper.write_wrapper_pid(st)
            path = os.path.join(directory, "wrapper.pid")
            with open(path, encoding="utf-8") as handle:
                self.assertEqual(handle.read(), str(os.getpid()))
            self.assertEqual(os.stat(path).st_mode & 0o777, 0o600)


if __name__ == "__main__":
    unittest.main()
