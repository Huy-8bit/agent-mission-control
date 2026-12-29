"""Hides credentials in text that other systems wrote. This file is copied, unchanged, into every plugin that uses it."""
from __future__ import annotations

import re

_SECRET = r"(?:password|passwd|pwd|mật khẩu|mat[_-]?khau|secret|api[_-]?key|api[_-]?token|access[_-]?token|client[_-]?secret)"
_RULES = [
    (re.compile(r"-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|\Z)", re.S), "<private-key>"),
    (re.compile(r"\b(gh[pousr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,}|ATATT[A-Za-z0-9_=\-]{20,}|xox[abp]-[A-Za-z0-9-]{10,}"
                r"|AKIA[A-Z0-9]{16}|sk-[A-Za-z0-9_-]{20,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]*)"), "<token>"),
    (re.compile(r"(?i)\b(authorization\\?\"?\s*[:=]\s*\\?\"?(?:basic|bearer)\s+)[^\s\"'\\,]+"), r"\1<redacted>"),
    (re.compile(r"(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{12,}"), r"\1<redacted>"),
    # A sign-on inside a message: APPLICATION,/I/PROCESS,USER/PASSWORD/COMPANY,...
    (re.compile(r"(,[^,\s]*/[A-Z]/(?:PROCESS|VALIDATE)[^,]*,)(?!U/P\b)([^/,\s]+)/(?!<)[^/,\s]+"), r"\1\2/<redacted>"),
    (re.compile(r"(://[^/\s:@]+:)[^@\s/]+@"), r"\1<redacted>@"),
    # <password>value</password>, also with a prefix or attributes
    (re.compile(r"(?i)(<(?:[\w.-]{1,60}:)?[\w.-]{0,60}?" + _SECRET + r"[\w.-]{0,60}(?:\s[^<>]{0,500})?>)(?!<)[^<]+"), r"\1<redacted>"),
    (re.compile(r"(?i)(" + _SECRET + r"[\w-]*\\?[\"']?\s*[=:]\s*\\?[\"']?)(?!<)([^\s\"'\\,;&|)}]{3,})"), r"\1<redacted>"),
]


def redact(text: str) -> str:
    for rule, mark in _RULES:
        text = rule.sub(mark, text)
    return text
