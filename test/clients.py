# noshow as redis-py sees it. Usage: python test/clients.py PORT
import sys
import redis

port = int(sys.argv[1])


def check(got, want):
    if got != want:
        sys.exit(f"redis-py: got {got!r}, want {want!r}")


for protocol in (2, 3):
    db = redis.Redis(port=port, protocol=protocol, decode_responses=True)
    a, b, job = f"py{protocol}:a", f"py{protocol}:b", f"py{protocol}:job"
    check(db.ping(), True)
    check(db.execute_command("SEEN", a, b), 2)
    check(db.get(a), "learning")
    check(db.get("nobody"), None)
    check(db.keys(f"py{protocol}:*"), [a, b])
    check(db.delete(b), 1)
    check(db.info()["loading"], 0)
    transaction = db.pipeline()  # MULTI and EXEC
    for i in range(1000):
        transaction.execute_command("SEEN", f"py{protocol}:many:{i}")
    check(transaction.execute(), [1] * 1000)
    pipeline = db.pipeline(transaction=False)
    pipeline.get(a)
    pipeline.execute_command("WHY", "py9:*")
    check(pipeline.execute(), ["learning", ["0 keys"]])
    news = db.pubsub()
    news.subscribe("missing", "cleared")
    check([news.get_message(timeout=5)["type"] for _ in range(2)], ["subscribe"] * 2)
    db.execute_command("EXPECT", job, "WITHIN", "200ms")
    message = news.get_message(timeout=5)
    check((message["channel"], message["data"]), ("missing", job))
    check(db.execute_command("MISSING", f"py{protocol}:*"), [job])
    db.execute_command("SEEN", job)
    message = news.get_message(timeout=5)
    check((message["channel"], message["data"]), ("cleared", job))
    try:
        db.set(a, 1)
        sys.exit("redis-py: SET was accepted")
    except redis.ResponseError as e:
        check("use SEEN key" in str(e), True)
print("redis-py", redis.__version__, "ok")
