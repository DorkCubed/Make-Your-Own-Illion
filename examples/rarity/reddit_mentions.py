#!/usr/bin/env python3
"""Rarity hook: how often each answer comes up on a subreddit.

Add to illion.xml (inside <rarity>):

    <source kind="command" name="reddit" weight="1"
            command="python3 ../../examples/rarity/reddit_mentions.py soccer"/>

The argument is the subreddit to search. Create a "script" app at
https://www.reddit.com/prefs/apps and put its credentials in the environment -
never in a file in the repo:

    export REDDIT_CLIENT_ID=...
    export REDDIT_CLIENT_SECRET=...
    export REDDIT_USER_AGENT="myillion/1.0 (by u/yourname)"

Uses only the Python standard library. Counts posts in the last year that
mention each answer (Reddit returns at most 100 per search, so the count tops
out there - fine for telling rare from common).
"""
import base64
import json
import sys
import time
import urllib.parse
import urllib.request
import os


def token(client_id: str, secret: str, agent: str) -> str:
    auth = base64.b64encode(f"{client_id}:{secret}".encode()).decode()
    req = urllib.request.Request(
        "https://www.reddit.com/api/v1/access_token",
        data=b"grant_type=client_credentials",
        headers={"Authorization": f"Basic {auth}", "User-Agent": agent},
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        return json.load(resp)["access_token"]


def mentions(sub: str, phrase: str, tok: str, agent: str) -> int:
    q = urllib.parse.urlencode({"q": f'"{phrase}"', "restrict_sr": "1", "limit": "100", "t": "year"})
    req = urllib.request.Request(
        f"https://oauth.reddit.com/r/{sub}/search?{q}",
        headers={"Authorization": f"Bearer {tok}", "User-Agent": agent},
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        return len(json.load(resp)["data"]["children"])


def main() -> None:
    if len(sys.argv) < 2:
        sys.exit("usage: reddit_mentions.py <subreddit>")
    sub = sys.argv[1]
    agent = os.environ.get("REDDIT_USER_AGENT", "illion-rarity-hook/1.0")
    try:
        tok = token(os.environ["REDDIT_CLIENT_ID"], os.environ["REDDIT_CLIENT_SECRET"], agent)
    except KeyError as e:
        sys.exit(f"set {e.args[0]} in the environment")

    req = json.load(sys.stdin)
    values = {}
    for a in req["answers"]:
        values[a["id"]] = mentions(sub, a["name"], tok, agent) + 0.5  # +0.5: never exactly zero
        time.sleep(1)  # stay well inside Reddit's rate limit
    json.dump({"values": values}, sys.stdout)


if __name__ == "__main__":
    main()
