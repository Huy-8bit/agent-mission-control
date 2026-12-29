"""A fake Kafka UI (Kafbat) with synthetic data: the routes that kafka-reader may use."""
import json
import re

from harness import Fake

CLUSTER = "local test"
ROOT = "/api/clusters/local%20test/topics"
ALLOWED = re.compile(re.escape(ROOT) + r"(?:/[A-Za-z0-9._-]+(?:/consumer-groups|/messages/v2)?)?")
TOPICS = ["orders.events", "orders.errors", "payments.events"]


def message(offset, value, partition=0, key="k1", headers=None, timestamp=None):
    return {"partition": partition, "offset": offset, "key": key, "value": value, "headers": headers or {},
            "timestamp": timestamp or f"2030-01-01T00:00:{offset:02d}.000Z"}


def stream(messages):
    events = [{"type": "PHASE", "phase": {"name": "Polling"}}, *({"type": "MESSAGE", "message": m} for m in messages),
              {"type": "DONE"}]
    return "".join(f"data:{json.dumps(e)}\n\n" for e in events).encode()


class FakeKafkaUi(Fake):
    """routes: {path below ROOT: answer, (code, headers, body), or function of the request}. per_page splits the list."""

    def __init__(self, test, routes=None, topics=TOPICS, per_page=100, cookie=""):
        self.routes, self.topics = routes or {}, list(topics)

        def answer(request):
            if cookie and request["headers"].get("Cookie") != cookie:
                return 401, {}, {"message": "sign in"}
            path = request["path"].removeprefix(ROOT)
            found = self.routes.get(path)
            if found is None and path == "":
                page = int(request["query"]["page"])
                return 200, {}, {"pageCount": -(-len(self.topics) // per_page) or 1,
                                 "topics": [{"name": n} for n in self.topics[(page - 1) * per_page:page * per_page]]}
            if found is None:
                return 404, {}, {"message": "not here"}
            found = found(request) if callable(found) else found
            return found if isinstance(found, tuple) else (200, {}, found)
        super().__init__(test, answer)

    def paths(self):
        return [r["path"] for r in self.seen]
