#!/usr/bin/env python3
"""Fault-injecting loopback proxy for the Windows lease end-to-end test.

The proxy forwards the real Windows agent to a real attention-gateway server.
A small JSON control file chooses how notification ACK requests are treated:

- pass: forward normally
- drop-before-forward: never let the ACK reach the server
- drop-after-forward-once: let the first ACK for each id reach the server, then
  drop the response and keep later retries from reaching the server

Every ACK attempt is appended to a JSONL log with whether it was forwarded.
"""

import argparse
import http.client
import json
import os
import re
import socket
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlsplit

ACK_RE = re.compile(r"^/api/v1/notifications/([^/]+)/ack$")


class LeaseProxy(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    server_version = "AGWLeaseProxy/1.0"

    def setup(self):
        super().setup()
        self.timeout = 10

    def log_message(self, fmt, *args):
        return

    def do_GET(self):
        self.handle_any()

    def do_POST(self):
        self.handle_any()

    def do_PATCH(self):
        self.handle_any()

    def do_DELETE(self):
        self.handle_any()

    def do_PUT(self):
        self.handle_any()

    def handle_any(self):
        length = int(self.headers.get("Content-Length") or "0")
        body = self.rfile.read(length) if length else b""
        ack = ACK_RE.match(self.path.split("?", 1)[0])
        mode = self.server.read_mode()
        action = "forward"

        if ack:
            action = self.server.ack_action(ack.group(1), mode)
            if action == "drop-before-forward":
                self.server.write_ack_event(ack.group(1), mode, False, body)
                self.close_without_response()
                return

        status, response_headers, response_body = self.forward(body)
        if ack:
            self.server.write_ack_event(ack.group(1), mode, True, body)

        if ack and action == "drop-response":
            self.close_without_response()
            return

        self.send_response(status)
        hop_by_hop = {"connection", "keep-alive", "proxy-authenticate", "proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade"}
        for name, value in response_headers:
            if name.lower() not in hop_by_hop and name.lower() != "content-length":
                self.send_header(name, value)
        self.send_header("Content-Length", str(len(response_body)))
        self.end_headers()
        if response_body:
            self.wfile.write(response_body)

    def forward(self, body):
        target = urlsplit(self.server.target)
        conn = http.client.HTTPConnection(target.hostname, target.port, timeout=10)
        headers = {k: v for k, v in self.headers.items() if k.lower() not in {"host", "connection", "content-length"}}
        conn.request(self.command, self.path, body=body, headers=headers)
        resp = conn.getresponse()
        response_body = resp.read()
        response_headers = list(resp.getheaders())
        status = resp.status
        conn.close()
        return status, response_headers, response_body

    def close_without_response(self):
        self.close_connection = True
        try:
            self.connection.shutdown(socket.SHUT_RDWR)
        except OSError:
            pass
        try:
            self.connection.close()
        except OSError:
            pass


class ProxyServer(ThreadingHTTPServer):
    daemon_threads = True

    def __init__(self, addr, target, control_path, ack_log_path):
        super().__init__(addr, LeaseProxy)
        self.target = target
        self.control_path = control_path
        self.ack_log_path = ack_log_path
        self.forwarded_once = set()
        self.lock = threading.Lock()

    def read_mode(self):
        try:
            with open(self.control_path, "r", encoding="utf-8") as f:
                return json.load(f).get("ackMode", "pass")
        except (OSError, ValueError):
            return "pass"

    def ack_action(self, notification_id, mode):
        if mode == "drop-before-forward":
            return "drop-before-forward"
        if mode == "drop-after-forward-once":
            with self.lock:
                if notification_id in self.forwarded_once:
                    return "drop-before-forward"
                self.forwarded_once.add(notification_id)
            return "drop-response"
        return "forward"

    def write_ack_event(self, notification_id, mode, forwarded, body):
        event = {
            "time": time.time(),
            "id": notification_id,
            "mode": mode,
            "forwarded": forwarded,
        }
        try:
            event["body"] = json.loads(body.decode("utf-8")) if body else {}
        except ValueError:
            event["body"] = None
        line = json.dumps(event, separators=(",", ":")) + "\n"
        os.makedirs(os.path.dirname(self.ack_log_path), exist_ok=True)
        with self.lock:
            with open(self.ack_log_path, "a", encoding="utf-8") as f:
                f.write(line)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--listen", required=True, help="host:port")
    parser.add_argument("--target", required=True, help="http://host:port")
    parser.add_argument("--control", required=True)
    parser.add_argument("--log", required=True)
    args = parser.parse_args()

    host, port = args.listen.rsplit(":", 1)
    server = ProxyServer((host, int(port)), args.target, args.control, args.log)
    server.serve_forever()


if __name__ == "__main__":
    main()
