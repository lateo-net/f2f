#!/usr/bin/env python3
"""Probe the public HTTP routes used by f2f clients behind a WSGI wrapper."""

import argparse
import http.client
import json
import math
import sys
import urllib.error
import urllib.parse
import urllib.request


def fetch(url, method="GET", data=None, timeout=10):
    """Request a public endpoint and return its status, headers, body, and final URL."""
    request = urllib.request.Request(
        url,
        data=data,
        headers={"User-Agent": "f2f-wsgi-diagnostic/1"},
        method=method,
    )
    try:
        response = urllib.request.urlopen(request, timeout=timeout)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        return response.status, response.headers, response.read(4096), response.geturl()


def show_result(label, result):
    """Print the response details useful for distinguishing wrapper and backend errors."""
    status, headers, body, final_url = result
    content_type = headers.get("Content-Type", "(missing)")
    server = headers.get("Server", "(missing)")
    preview = body.decode("utf-8", errors="replace").strip().replace("\n", " ")[:240]
    print(f"{label}: HTTP {status} at {final_url}")
    print(f"  Content-Type: {content_type}; Server: {server}")
    if preview:
        print(f"  Body: {preview}")


def main():
    """Run read-only client-route checks and return a failure status when any check fails."""
    parser = argparse.ArgumentParser(
        description="Check the public f2f WSGI HTTP routes from a client network."
    )
    parser.add_argument("base_url", help="Public server URL, including any path prefix")
    parser.add_argument("--timeout", type=float, default=10, help="Per-request timeout in seconds")
    args = parser.parse_args()

    base_url = args.base_url.rstrip("/")
    parsed_url = urllib.parse.urlsplit(base_url)
    if (
        parsed_url.scheme not in ("http", "https")
        or not parsed_url.netloc
        or not parsed_url.hostname
        or parsed_url.query
        or parsed_url.fragment
        or not math.isfinite(args.timeout)
        or args.timeout <= 0
    ):
        parser.error("use an http(s) base URL without query/fragment and a positive finite timeout")

    failures = 0
    try:
        health = fetch(base_url + "/health", timeout=args.timeout)
        show_result("health", health)
        if health[0] != 200 or health[2].strip() != b"ok":
            print("  FAIL: expected HTTP 200 with body 'ok'")
            failures += 1
        else:
            print("  PASS")

        info = fetch(base_url + "/v1/info", timeout=args.timeout)
        show_result("client startup probe", info)
        try:
            payload = json.loads(info[2])
            valid_info = isinstance(payload, dict) and isinstance(payload.get("client_ports"), list)
        except (UnicodeDecodeError, json.JSONDecodeError):
            valid_info = False
        if not 200 <= info[0] < 300 or not valid_info:
            print("  FAIL: expected a 2xx JSON object containing client_ports")
            failures += 1
        else:
            print("  PASS: valid /v1/info JSON")

        presence = fetch(
            base_url + "/v1/presence",
            method="POST",
            data=b"{}",
            timeout=args.timeout,
        )
        show_result("presence POST/body forwarding", presence)
        if presence[0] != 400 or b"bad public key" not in presence[2].lower():
            print("  FAIL: expected HTTP 400 'bad public key' for the diagnostic request")
            failures += 1
        else:
            print("  PASS: POST body reached the handler (no presence was created)")
    except (OSError, TimeoutError, ValueError, http.client.HTTPException) as error:
        print(f"FAIL: request could not be completed: {error}", file=sys.stderr)
        failures += 1

    if failures:
        print(f"\n{failures} check(s) failed.")
        return 1
    print("\nAll HTTP checks passed. This does not test inbound peer-port reachability.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
