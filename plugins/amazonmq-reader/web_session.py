"""The signed-in connection to the MQ UI: a form sign-in with a session cookie, standard library only.

safe_http.py cannot do this: the sign-in is answered with a redirect to a POST, and an ended session with a redirect to
the sign-in page. The protections are the same:
  * https only; plain http only to this machine (check_base of safe_http);
  * only the three pages with their listed parameters are sent with GET, and one POST: the sign-in form;
  * no redirect is ever followed, so the password and the cookie go to the configured address only. A redirect that
    names the same host (also with http, where a proxy ends TLS) is only read; one to another host is an error;
  * certificates are always checked; the time and the size of an answer are limited.
"""
from __future__ import annotations

import http.client
import http.cookiejar
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request

from mcp_stdio import ToolError
from safe_http import LOOPBACK

LOGIN = "/login"
MIN_COOKIE = 8  # a shorter cookie value is no secret, and hiding it would cut words out of queue names
PAGES = {"/queues": frozenset(), "/queue": frozenset({"name", "tab", "q"}), "/message": frozenset({"queue", "id"})}


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *_args):
        return None


class Session:
    def __init__(self, base: str, hide, timeout: int = 60, max_bytes: int = 16 * 1024 * 1024, ca_file: str = ""):
        """base: a URL that check_base accepted. hide: called with every cookie value, to keep it out of answers."""
        self.base, self.hide, self.timeout, self.max_bytes = base, hide, timeout, max_bytes
        at = urllib.parse.urlsplit(base)
        try:
            context = ssl.create_default_context(cafile=ca_file or None)
        except (OSError, ssl.SSLError):
            raise ToolError("The CA certificate file of the settings cannot be read as PEM.") from None
        # Nothing on this machine is asked through a proxy: it would see what is sent in the clear.
        proxies = [urllib.request.ProxyHandler({})] if at.hostname in LOOPBACK else []
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(_NoRedirect, urllib.request.HTTPSHandler(context=context),
                                                  urllib.request.HTTPCookieProcessor(self.jar), *proxies)

    def get(self, path: str, params: dict | None = None) -> str | None:
        """The text of one page, or None when the UI asks to sign in (by status or redirect)."""
        params = params or {}
        if path not in PAGES or not set(params) <= PAGES[path] or params.get("tab", "messages") != "messages":
            raise ToolError("Refused: this is not one of the read-only pages of this plugin.")
        url = self.base + path + (f"?{urllib.parse.urlencode(params)}" if params else "")
        code, target, body = self._send("GET", path, url)
        if code == 401 or (target is not None and target.endswith(LOGIN)):
            return None
        if target is not None:
            raise ToolError(f"Refused: the answer to GET {path} is a redirect.")
        if code != 200:
            raise ToolError(f"HTTP {code} on GET {path}.")
        return body

    def sign_in(self, user: str, password: str) -> str | None:
        """Sends the form. None when the UI refused it, else the text of the answer (empty after a redirect)."""
        self.jar.clear()
        code, target, body = self._send("POST", LOGIN, self.base + LOGIN,
                                        urllib.parse.urlencode({"u": user, "p": password}).encode())
        if code in (401, 403) or (target is not None and target.endswith(LOGIN)):
            return None
        if target is not None:
            return ""
        if code != 200:
            raise ToolError(f"HTTP {code} on POST {LOGIN}.")
        return body

    def _send(self, method: str, path: str, url: str, data: bytes | None = None) -> tuple[int, str | None, str]:
        """(status, path of a redirect on the same host or None, text)."""
        headers = {"User-Agent": "amazonmq-reader (read-only)"}
        if data is not None:
            headers["Content-Type"] = "application/x-www-form-urlencoded"
        until = time.monotonic() + self.timeout
        request = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            try:
                with self.opener.open(request, timeout=self.timeout) as answer:
                    return answer.status, None, self._read(answer, until)
            except urllib.error.HTTPError as exc:
                with exc:
                    location = exc.headers.get("Location")
                    if exc.code not in (301, 302, 303, 307, 308) or not location:
                        return exc.code, None, ""
                return exc.code, self._same_host(url, location, method, path), ""
            finally:
                for cookie in self.jar:
                    value = (cookie.value or "").strip('"')
                    if len(value) >= MIN_COOKIE:
                        self.hide(cookie.value)
                        self.hide(value)
        except urllib.error.URLError as exc:
            raise ToolError(f"Network error on {method} {path}: {str(exc.reason)[:200]}") from None
        except TimeoutError:
            raise ToolError(f"No answer to {method} {path} within {self.timeout} s.") from None
        except (OSError, http.client.HTTPException) as exc:
            raise ToolError(f"Network error on {method} {path}: {type(exc).__name__}") from None

    def _same_host(self, url: str, location: str, method: str, path: str) -> str:
        try:
            new = urllib.parse.urlsplit(urllib.parse.urljoin(url, location))
            same = new.username is None and new.scheme in ("http", "https") \
                and new.hostname == urllib.parse.urlsplit(self.base).hostname
        except ValueError:
            same = False
        if not same:
            raise ToolError(f"Refused: the answer to {method} {path} is a redirect to another host.")
        return new.path.rstrip("/")

    def _read(self, answer, until: float) -> str:
        parts, size = [], 0
        while True:
            part = answer.read1(65536)
            if not part:
                if answer.length:
                    raise ToolError("The answer ended too early.")
                return b"".join(parts).decode("utf-8", "replace")
            size += len(part)
            if size > self.max_bytes:
                raise ToolError(f"The answer is larger than the limit of {self.max_bytes} bytes.")
            if time.monotonic() > until:
                raise ToolError(f"The answer took longer than {self.timeout} s.")
            parts.append(part)
