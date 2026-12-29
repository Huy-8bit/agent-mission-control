"""An HTTP client that can only send the requests a plugin lists, standard library only.

This file is copied, unchanged, into every plugin that uses it, because a plugin must work alone.

Rules:
  * https only; plain http only to this machine (127.0.0.1, localhost, ::1);
  * only the listed pairs of method and path are sent, also after a redirect;
  * a redirect to another host is refused unless the plugin names the host, and then goes without credentials;
  * certificates are always checked; the time and the size of an answer are limited.
"""
from __future__ import annotations

import http.client
import http.cookiejar
import re
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request

from mcp_stdio import ToolError

LOOPBACK = ("127.0.0.1", "localhost", "::1")
_PATH = re.compile(r"(?:/[A-Za-z0-9._~!$&'()*+,;=:@%-]+)*/?")
# Also letters, digits, '-', '.' and '_': nothing needs them encoded, and a check of the path would not recognise them.
_ENCODED = re.compile(r"%(?![0-9A-F]{2})|%(?:[01].|2[DEF]|3[0-9]|4[1-9A-F]|5[0-9ACF]|6[1-9A-F]|7[0-9AF])", re.I)


class HttpError(ToolError):
    def __init__(self, code: int, method: str, path: str, body: bytes, retry_after: str = ""):
        super().__init__(f"HTTP {code} on {method} {path}" + (f" (retry after {retry_after})" if retry_after else ""))
        self.code, self.body = code, body


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *_args):
        return None


def safe_path(path: str) -> bool:
    """No way out of the folder: no '..', no empty segment, nothing encoded that could hide a slash, a dot or a word."""
    return bool(_PATH.fullmatch(path)) and not _ENCODED.search(path) \
        and not any(part in (".", "..") for part in path.split("/"))


def check_base(url: str, title: str, loopback_only: bool = False) -> str:
    """Checks a base URL from the settings and returns it without the last slash."""
    if not url:
        raise ToolError(f"'{title}' is not set. The user enters it in the plugin settings.")
    try:
        at = urllib.parse.urlsplit(url)
        host, _ = at.hostname, at.port
    except ValueError:
        raise ToolError(f"'{title}' is not a valid URL.") from None
    if at.username is not None or at.password is not None or "?" in url or "#" in url:
        raise ToolError(f"'{title}' must not hold a user, a password, a query or a fragment.")
    if not host or not re.fullmatch(r"[A-Za-z0-9.-]+|[0-9A-Fa-f:]+", host) or not safe_path(at.path):
        raise ToolError(f"'{title}' is not a valid URL.")
    if loopback_only and host not in LOOPBACK:
        raise ToolError(f"'{title}' must point to this machine (127.0.0.1 or localhost): the password goes nowhere else.")
    if at.scheme != "https" and not (at.scheme == "http" and host in LOOPBACK):
        raise ToolError(f"'{title}' must start with https:// (plain http only to this machine).")
    return url.rstrip("/")


def _origin(at: urllib.parse.SplitResult) -> tuple:
    return at.scheme, at.hostname, at.port or {"https": 443, "http": 80}.get(at.scheme)


class Client:
    def __init__(self, base: str, allow: list[tuple[str, str]], headers: dict | None = None,
                 redirect_hosts: tuple = (), timeout: int = 60, max_bytes: int = 16 * 1024 * 1024, ca_file: str = ""):
        """base: a URL that check_base accepted. allow: (method, pattern of the whole path below base)."""
        self.base = urllib.parse.urlsplit(base)
        self.allow = [(method, re.compile(pattern)) for method, pattern in allow]
        self.headers = headers or {}
        self.redirect_hosts, self.timeout, self.max_bytes = redirect_hosts, timeout, max_bytes
        try:
            context = ssl.create_default_context(cafile=ca_file or None)
        except (OSError, ssl.SSLError):
            raise ToolError("The CA certificate file of the settings cannot be read as PEM.") from None
        # Nothing on this machine is asked through a proxy: it would see what is sent in the clear.
        proxies = [urllib.request.ProxyHandler({})] if self.base.hostname in LOOPBACK else []
        tls = urllib.request.HTTPSHandler(context=context)
        self._with_login = urllib.request.build_opener(
            _NoRedirect, tls, urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()), *proxies)
        self._plain = urllib.request.build_opener(_NoRedirect, tls, *proxies)

    def _check(self, method: str, path: str) -> None:
        if not safe_path(path) or not any(m == method and p.fullmatch(path) for m, p in self.allow):
            raise ToolError(f"Refused: {method} {path[:200]} is not in the list of read-only requests of this plugin.")

    def request(self, method: str, path: str, query: dict | None = None, body: bytes | None = None,
                headers: dict | None = None, sink=None, max_bytes: int = 0) -> bytes:
        """Sends one listed request. With sink, the answer goes there in parts and b"" is returned."""
        self._check(method, path)
        until = time.monotonic() + self.timeout
        query = {k: v for k, v in (query or {}).items() if v is not None}
        url = urllib.parse.urlunsplit((self.base.scheme, self.base.netloc, self.base.path + path,
                                       urllib.parse.urlencode(query), ""))
        opener, sent = self._with_login, {**self.headers, **(headers or {})}
        for _ in range(4):
            req = urllib.request.Request(url, data=body, headers=sent, method=method)
            try:
                with opener.open(req, timeout=self.timeout) as answer:
                    return self._read(answer, until, sink, max_bytes or self.max_bytes)
            except urllib.error.HTTPError as exc:
                with exc:
                    target = exc.headers.get("Location")
                    if exc.code not in (301, 302, 303, 307, 308) or not target:
                        raise HttpError(exc.code, method, path, self._error_body(exc),
                                        re.sub(r"[^\w ,:]", "", exc.headers.get("Retry-After") or "")[:40]) from None
                if method != "GET":
                    raise ToolError(f"Refused: the answer to {method} {path} is a redirect.") from None
                url, same = self._follow(url, target)
                if not same:
                    # Another host: no credentials, no cookies, and it stays that way for the rest of the chain.
                    opener, sent = self._plain, {"Accept": "*/*"}
            except urllib.error.URLError as exc:
                raise ToolError(f"Network error on {method} {path}: {str(exc.reason)[:200]}") from None
            except TimeoutError:
                raise ToolError(f"No answer to {method} {path} within {self.timeout} s.") from None
            except (OSError, http.client.HTTPException) as exc:
                raise ToolError(f"Network error on {method} {path}: {type(exc).__name__}") from None
        raise ToolError(f"Too many redirects on {method} {path}.")

    def _follow(self, url: str, target: str) -> tuple[str, bool]:
        try:
            new = urllib.parse.urlsplit(urllib.parse.urljoin(url, target))
            same = _origin(new) == _origin(self.base)
        except ValueError:
            raise ToolError("Refused: a redirect to an invalid address.") from None
        if new.username is not None or not re.fullmatch(r"[\x21-\x7e]*", new.geturl()):
            raise ToolError("Refused: a redirect to an invalid address.")
        if same:
            if not new.path.startswith(self.base.path):
                raise ToolError("Refused: a redirect out of the base path.")
            self._check("GET", new.path[len(self.base.path):])
        elif new.scheme != "https" or new.port not in (None, 443) or new.hostname not in self.redirect_hosts:
            raise ToolError(f"Refused: a redirect to {str(new.hostname)[:100]}, which this plugin does not list.")
        return new._replace(fragment="").geturl(), same

    def _read(self, answer, until: float, sink, limit: int) -> bytes:
        parts, size = [], 0
        while True:
            part = answer.read1(65536)
            if not part:
                if answer.length:
                    raise ToolError("The answer ended too early.")
                return b"".join(parts)
            size += len(part)
            if size > limit:
                raise ToolError(f"The answer is larger than the limit of {limit} bytes.")
            if time.monotonic() > until:
                raise ToolError(f"The answer took longer than {self.timeout} s.")
            if sink:
                sink(part)
            else:
                parts.append(part)

    @staticmethod
    def _error_body(exc) -> bytes:
        try:
            return exc.read(65536)
        except (OSError, http.client.HTTPException):
            return b""
