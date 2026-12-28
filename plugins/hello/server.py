"""The tools of the hello plugin. Copy this folder and replace them with yours."""
from __future__ import annotations

import sys
from pathlib import Path

sys.dont_write_bytecode = True  # an installed plugin is read only and must not change

from mcp_stdio import Server, setting  # noqa: E402

server = Server(Path(__file__).resolve().parent)


@server.tool("say_hello", "Greets a name with the configured greeting.",
             {"name": {"type": "string", "minLength": 1, "maxLength": 100, "description": "Who to greet."}},
             required=("name",))
def say_hello(name: str) -> str:
    return f"{setting('HELLO_GREETING', 'Hello')}, {name}!"


@server.tool("secret_status", "Tells whether the sample secret is set, never its value.")
def secret_status() -> str:
    # server.secret() also hides the value in every later answer and log line.
    return "The sample secret is set." if server.secret("HELLO_SECRET", "Sample secret", required=False) \
        else "The sample secret is not set."


if __name__ == "__main__":
    server.run()
