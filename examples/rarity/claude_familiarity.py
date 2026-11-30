#!/usr/bin/env python3
"""Rarity hook: ask Claude what share of players would give each answer.

Add to illion.xml (inside <rarity>):

    <source kind="command" name="claude" weight="1"
            command="python3 ../../examples/rarity/claude_familiarity.py"/>

The command runs inside the illion's folder. Needs `pip install anthropic`
and an API key in the environment - never in a file in the repo:

    export ANTHROPIC_API_KEY=...        (on a server: /etc/illion/env)

Reads the question as JSON on stdin and prints
{"values": {answer_id: percent}, "notes": {answer_id: "..."}} on stdout.
"""
import json
import sys

import anthropic

SCHEMA = {
    "type": "object",
    "properties": {
        "answers": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "id": {"type": "string"},
                    "percent": {"type": "number"},
                    "note": {"type": "string"},
                },
                "required": ["id", "percent", "note"],
                "additionalProperties": False,
            },
        }
    },
    "required": ["answers"],
    "additionalProperties": False,
}


def main() -> None:
    req = json.load(sys.stdin)
    q = req["question"]
    lines = [f'- {a["id"]}: {a["name"]}' for a in req["answers"]]
    prompt = (
        "A trivia game asks players to give ONE correct answer to a question; rarer answers score more.\n"
        f'Question: {q["prompt"]}\n'
        + (f'Hint shown to players: {q["hint"]}\n' if q.get("hint") else "")
        + "Valid answers (id: name):\n"
        + "\n".join(lines)
        + "\n\nFor each answer, estimate the percentage of typical players who would give it "
        "(the percentages should add up to about 100). For answers that are obscure but genuinely "
        "worth knowing, write a one-sentence note saying why; otherwise leave the note empty."
    )

    client = anthropic.Anthropic()  # reads ANTHROPIC_API_KEY
    response = client.beta.messages.create(
        model="claude-opus-5-5",
        max_tokens=16000,
        # If a safety classifier declines, retry on a suitable model in the same call.
        betas=["server-side-fallback-2026-07-01"],
        fallbacks="default",
        output_config={
            "effort": "low",
            "format": {"type": "json_schema", "schema": SCHEMA},
        },
        messages=[{"role": "user", "content": prompt}],
    )
    if response.stop_reason == "refusal":
        sys.exit("Claude declined to estimate this question")

    text = "".join(block.text for block in response.content if block.type == "text")
    data = json.loads(text)
    known = {a["id"] for a in req["answers"]}
    out = {"values": {}, "notes": {}}
    for a in data["answers"]:
        if a["id"] not in known:
            continue
        out["values"][a["id"]] = max(float(a["percent"]), 0.01)
        if a["note"].strip():
            out["notes"][a["id"]] = a["note"].strip()
    json.dump(out, sys.stdout)


if __name__ == "__main__":
    main()
