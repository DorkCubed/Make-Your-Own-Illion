# Your own rarity sources

Wikimedia data is the built-in way to guess how rare an answer is. You can add your own source
(Reddit, an AI model, your own spreadsheet) as a **hook**: illion sends your code the question
and its candidate answers, and your code replies with numbers, tiers or notes.

```xml
<rarity>
  <source kind="pageviews" project="en.wikipedia" weight="1"/>
  <source kind="command" name="reddit" weight="1" command="python3 ../../examples/rarity/reddit_mentions.py soccer"/>
  <source kind="http"    name="mine"   weight="2" url="https://my-service.example/rarity" tokenEnv="MY_RARITY_TOKEN"/>
</rarity>
```

| `kind` | How it's called |
|---|---|
| `command` | Runs a command in the illion's folder. The request goes in as JSON on stdin, and the reply comes back as JSON on stdout. |
| `http` | POSTs the request JSON to `url`. With `tokenEnv`, it sends `Authorization: Bearer $THAT_VAR`. |
| `go` | Calls a Go function registered with `autofill.RegisterHook("name", fn)`, for forks of the engine. |

Each hook gets `timeout` seconds (default 120). If a hook fails, illion shows a warning and
carries on with the other sources.

## The request

```json
{
  "illion": "Brazillion",
  "date": "2026-12-02",
  "question": {"id": "libertadores-br", "prompt": "Name a Brazilian club...", "hint": "...", "contexts": ["Copa Libertadores"]},
  "answers": [
    {"id": "santos", "name": "Santos", "aliases": ["Santos FC"], "wiki": "Santos FC",
     "signals": {"pageviews:en.wikipedia": 47372, "pageviews:pt.wikipedia": 23073}}
  ],
  "tiers": ["common", "uncommon", "rare", "deep", "elite"]
}
```

`date` is `"pool"` for questions that aren't scheduled yet.

## The reply

Every field is optional:

```json
{
  "values": {"santos": 120, "cruzeiro": 8},
  "tiers":  {"cruzeiro": "elite"},
  "notes":  {"cruzeiro": "Won it in 1976 and 1997."}
}
```

- **`values`** are popularity numbers: bigger means more players would say it. They're turned
  into shares and averaged with the other sources by `weight`, so any scale works, whether
  counts, percentages or scores. Answers with no Wikipedia article can still be scored this way.
- **`tiers`** force an answer's tier. That's useful if you'd rather build your own tier
  allocation completely: give your hook a high weight, or return a tier for every answer.
- **`notes`** fill in an answer's note when it doesn't already have one.

Human decisions always win. Answers marked `reviewed` or `locked` keep their tier, and notes
you wrote are never replaced.

## API keys

Keep keys in **environment variables**, never in a file in the repository:

- **Locally:** `export ANTHROPIC_API_KEY=...`
- **On a server installed with `illion service install`:** put them in `/etc/illion/env`, one
  `NAME=value` per line, readable only by root (`chmod 600`).

## Examples

- [`template.py`](template.py) needs no keys. Copy it to start your own hook.
- [`reddit_mentions.py`](reddit_mentions.py) counts mentions in a subreddit over the last year.
  It needs `REDDIT_CLIENT_ID`, `REDDIT_CLIENT_SECRET` and `REDDIT_USER_AGENT`, and uses only the
  standard library.
- [`claude_familiarity.py`](claude_familiarity.py) asks Claude to estimate the percentage of
  players who would give each answer, and drafts notes for obscure ones. It needs
  `ANTHROPIC_API_KEY` and `pip install anthropic`. It turns on Anthropic's server-side refusal
  fallback, so a declined request is retried on another model within the same call.
