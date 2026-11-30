#!/usr/bin/env python3
"""The smallest possible rarity hook - copy it and make it yours.

    <source kind="command" name="mine" weight="1" command="python3 my_hook.py"/>

stdin  (JSON): {"illion", "date", "question": {"id", "prompt", "hint", "contexts"},
                "answers": [{"id", "name", "aliases", "wiki", "signals": {"pageviews:en.wikipedia": 1234, ...}}],
                "tiers": ["common", "uncommon", ...]}
stdout (JSON): {"values": {id: number},   bigger = more players would say it (optional)
                "tiers":  {id: tier_id},  force a tier (optional; reviewed answers are never touched)
                "notes":  {id: "text"}}   fills empty notes (optional)

Anything printed to stderr ends up in illion's warnings if the hook fails.
This example says shorter names come to mind more easily, and that any answer
of four words or more is a deep cut.
"""
import json
import sys

req = json.load(sys.stdin)
out = {"values": {}, "tiers": {}}
for a in req["answers"]:
    out["values"][a["id"]] = 100 / (1 + len(a["name"]))
    if len(a["name"].split()) >= 4 and "deep" in req["tiers"]:
        out["tiers"][a["id"]] = "deep"
json.dump(out, sys.stdout)
