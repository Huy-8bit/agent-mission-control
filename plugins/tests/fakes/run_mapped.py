"""Starts a plugin server for a test. Every connection goes to a fake on this machine; an unknown host is refused.

usage: run_mapped.py <server.py>, with FAKE_HOSTS="host:port=local port,..."
"""
import os
import runpy
import socket
import sys

LOCAL = dict(item.rsplit("=", 1) for item in os.environ.get("FAKE_HOSTS", "").split(",") if item)
real = socket.create_connection


def create_connection(address, *args, **kwargs):
    host, port = address[0], address[1]
    if f"{host}:{port}" in LOCAL:
        port = int(LOCAL[f"{host}:{port}"])
    elif host not in ("127.0.0.1", "localhost") or not 17400 <= port <= 17499:
        raise OSError(f"the test tried to reach {host}:{port}")
    return real(("127.0.0.1", port), *args, **kwargs)


socket.create_connection = create_connection
sys.path[0] = os.path.dirname(os.path.abspath(sys.argv[1]))
sys.argv = sys.argv[1:]
runpy.run_path(sys.argv[0], run_name="__main__")
