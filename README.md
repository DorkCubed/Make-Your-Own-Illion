# Make Your Own Illion

Build your own daily **rarity trivia game** in Go. Each question has many correct answers, and the
rarer the answer you give, the more it scores. You write the questions, `illion autofill` drafts
the answers and how rare each one is from Wikimedia data, you check the drafts in a local review
page, and a single Go binary serves the game.

The sample game, **Brazillion** ⚽, is about football.

> **Inspired by [Krillion](https://krillion.io).** This project is a fan-made engine. It isn't
> affiliated with Krillion or its creators and uses none of their name, artwork, wording or
> questions. If you build a game with it, please do the same: pick your own name and look, and
> write your own questions.

---

## Quick start

You need Go 1.26 or newer. With `GOTOOLCHAIN=auto`, the default, an older Go downloads it for you.

```sh
go run ./cmd/illion serve  --dir illions/brazillion --today 2026-11-30   # play: http://localhost:8080
go run ./cmd/illion review --dir illions/brazillion                      # edit answers: http://127.0.0.1:8090
```

`--today` pins the date so you can play the sample's first day. Any date after the last
scheduled day gets a **rerun**: a repeatable random mix of past questions.

```sh
go install github.com/dorkcubed/Make-Your-Own-Illion/cmd/illion@latest   # puts `illion` on your PATH
```

## Make your own

```sh
illion new illions/planetillion --name Planetillion
illion autofill --dir illions/planetillion     # draft answers from Wikimedia
illion review   --dir illions/planetillion     # check them in your browser
illion serve    --dir illions/planetillion
```

| File | What it's for |
|---|---|
| `illion.xml` | Name, rules, tiers, rarity sources, player data, what happens on empty dates |
| `theme.xml` | Colours (light and dark), fonts, logo, tier colours and share emoji |
| `questions.xml` | One `<day date="…">` per date, plus a `<pool>` of questions without a date yet |
| `answers/<date>.xml` | Each day's valid answers: drafted by autofill, checked by you |

## How a game plays

```xml
<rules answersPerQuestion="1" maxAttempts="0" timeLimit="30"/>
```

- **Unlimited attempts by default.** A wrong answer, or one that isn't on the list, just means
  "try again" until the clock runs out. Players can also give up on a question. Set
  `maxAttempts` to cap tries.
- **Checking an answer never costs time.** The page pauses its countdown while the server checks
  each answer. The server keeps the real clock, so reloading doesn't reset the timer. It allows
  5 s of slack plus 2 s per answer checked (15 s at most), so a tampered page can't pause the
  clock indefinitely.
- **Autocorrect.** Matching runs in three steps:
  1. **Exact:** ignores case, accents, punctuation and spacing. A valid answer typed exactly
     always counts as that answer, so "Austria" is never "corrected" to "Australia".
  2. **Partial:** whole words that fit exactly one answer, so `messi` becomes Lionel Messi.
  3. **Typos:** `ronaldino` becomes Ronaldinho.

  If an input fits several answers, as `Ronaldo` does, the player is asked which one they meant,
  and that doesn't use up an attempt.
- **Wrong answers with reasons.** `<wrong>` entries turn a miss into a fact ("Co-hosting in 2030,
  not yet!").
- **Sharing.** The results screen has a spoiler-free **Share** button; it opens the share sheet
  on phones and copies the text elsewhere. A reveal of every answer, with notes and "% of
  players", unlocks once you finish.

## How rarity is decided

### Tiers come from normalised percentages

Each answer gets a **rarity**: the percentage of players who'd give a *more popular* answer to
the same question. The most popular answer scores 0, and an answer almost nobody gives scores
close to 100. Tiers are rarity boundaries:

```xml
<tier id="common"   label="Common"   points="10"  minRarity="0"/>
<tier id="uncommon" label="Uncommon" points="30"  minRarity="50"/>
<tier id="rare"     label="Rare"     points="60"  minRarity="75"/>
<tier id="deep"     label="Deep Cut" points="85"  minRarity="90"/>
<tier id="elite"    label="Elite"    points="100" elite="true" minRarity="75"/>
```

Rarity is relative to the question, so a question with 12 answers spreads across the tiers just
as one with 50 does. Brazillion's 12 Libertadores winners come out as 6 common, 3 uncommon,
2 rare and 1 deep cut.

### Sources: any Wikimedia project, weighted

```xml
<rarity months="12" curve="0.5">
  <source kind="pageviews"   project="en.wikipedia" weight="1"/>
  <source kind="pageviews"   project="pt.wikipedia" weight="1"/>
  <source kind="clickstream" project="pt.wikipedia" weight="1"/>
</rarity>
```

- **pageviews**: the median monthly views of the answer's article over the last 12 months. The
  median ignores one-off spikes. It works with any project: `pt.wikipedia`, `es.wikipedia`,
  `en.wiktionary` and so on.
- **clickstream**: how often readers click from the question's `<context>` article to the
  answer's article. This measures popularity *in context*: clicks from "Copa Libertadores" to
  each club, rather than how famous each club is overall. It streams Wikimedia's monthly dump
  (17 MB for Portuguese, about 460 MB for English) and caches the result for each context article.
  Available for the de, en, es, fa, fr, it, ja, pl, pt, ru and zh Wikipedias.
- **Projects:** `<candidate wiki="…">` titles are on the first source's project. Titles on
  other projects are found through Wikidata.
- **Combining:** each source's numbers become shares within the question, and the shares are
  averaged by `weight`.
- **curve** dampens the raw numbers (`value^curve`) before they become shares. Readership is
  much more top-heavy than what people actually recall: a superstar's article can get 300 times
  a legend's views without being 300 times likelier to be named.

### Elite is not "the rarest"

An elite answer is obscure *and* worth knowing. Autofill suggests answers that are rarer than the
elite tier's `minRarity` but covered by many language editions of Wikipedia (Wikidata
sitelinks): notable around the world, but little read about now. The `max` setting caps how many
each question can have, and you decide in review.

### Player data (a toggle), settled at midnight

```xml
<playerData enabled="true" priorWeight="50" minPlayers="20" settle="midnight"/>
```

Once `minPlayers` have answered a question, each answer's share blends the Wikimedia estimate
with what players actually said:
`(priorWeight × estimate + times_said) / (priorWeight + total)`.

- **`settle="midnight"`** (the default): points shown during the day are provisional. Once the
  day is over, everyone's points are recalculated from the final counts, so early and late
  players are scored the same.
- **Live answers only.** Only answers given on the day itself count. Plays from the archive
  can't shift a settled day.
- **Elite.** Player data can knock an answer out of elite but can never promote one.
- **Locked** answers never move.

### Check the predictions

```sh
illion report --dir illions/brazillion --db illion.db --date 2026-11-30
```

For each answer, the report compares the predicted tier with what players actually did. It also
ranks each source by how well it predicted real answers (rank correlation), so you know which
weight to raise, and lists the most common answers that matched nothing (missing aliases or
forgotten answers).

## Scheduling

- **`<day date="…">`**: fixed dates.
- **`<pool>`**: questions without a date. `illion schedule --ahead 14` moves them onto empty
  dates. It edits `questions.xml` as text, so your comments and formatting survive.
- **Reruns**: on a date with nothing scheduled, `<schedule fallback="rerun" questions="3"
  cooldown="7"/>` replays a random mix of past questions. It's the same mix for everyone on a
  given date, and skips questions first played in the last `cooldown` days.

## Reviewing answers

`illion review` opens a local page (127.0.0.1 only) that lists every day with what still needs
checking. For each answer you can:

- change its tier
- edit its name, aliases and note
- mark it reviewed or locked
- add or remove answers and wrong answers

Hovering an answer's share shows the raw numbers from each source. Buttons run autofill, re-score
a day, and schedule pool questions. Ctrl+S saves straight to `answers/<date>.xml`.

The answers file looks like this:

```xml
<answer id="cruzeiro" tier="deep" share="0.065" rarity="93.5" reviewed="true">
  <name>Cruzeiro</name>
  <alias>Cruzeiro Esporte Clube</alias>
  <wiki>Cruzeiro EC</wiki>
  <signals sitelinks="56">
    <signal kind="pageviews"   project="en.wikipedia" title="Cruzeiro EC" value="…"/>
    <signal kind="pageviews"   project="pt.wikipedia" title="Cruzeiro Esporte Clube" value="…"/>
    <signal kind="clickstream" project="pt.wikipedia" title="Cruzeiro Esporte Clube" value="…"/>
  </signals>
</answer>
```

- `reviewed="true"`: autofill keeps updating the numbers but never changes the tier or adds aliases.
- `locked="true"`: nothing ever changes the answer.

## Theme

`theme.xml` controls the look: hex colours for light and dark mode, CSS font stacks plus an
optional `https://` font stylesheet, a logo (an emoji, or an image in the folder), and each
tier's colour and share emoji. Values that aren't valid hex colours or plain font names are
ignored, so a typo can't break the page.

## GitHub Actions

| Workflow | When | What |
|---|---|---|
| `ci.yml` | Every push and PR | `go vet`, `go test`, and `illion validate` on every illion. Problems appear as annotations on the file. |
| `daily-autofill.yml` | Daily at 06:17 UTC, or by hand | Schedules pool questions onto empty dates and drafts answers for the next 7 days, then opens a **review PR** with a checklist. Opens an issue when the schedule runs dry. |

To let the daily workflow open pull requests, go to **Settings → Actions → General → Workflow
permissions**, choose "Read and write permissions", and tick "Allow GitHub Actions to create and
approve pull requests". PRs opened with the default token don't trigger CI; to fix that, use a
fine-grained token or a GitHub App token.

The workflow uses your repository URL as the contact in its Wikimedia User-Agent. Locally, pass
`--contact` or set `ILLION_CONTACT` to a URL or email you own
([Wikimedia User-Agent policy](https://meta.wikimedia.org/wiki/User-Agent_policy)).

## Deploying

`illion serve` is one binary with the web page built in. It stores guesses in SQLite (pure Go,
no cgo needed). Keep that file on persistent storage.

```sh
docker build -t brazillion .
docker run -p 8080:8080 -v illion-data:/data brazillion
```

- **Port:** listens on `$PORT` when it's set.
- **Hot reload:** reloads your XML when the files change, so new days go live without a restart.
- **Timezone:** decides "today" in your illion's `timezone`.
- **Spoilers:** never serves future days.

## Commands

| Command | |
|---|---|
| `illion new <dir> --name X` | Start a new illion |
| `illion validate --dir D [--strict] [--today DATE]` | Check every file (alias: `lint`) |
| `illion schedule --dir D [--ahead 14] [--per-day N]` | Move pool questions onto empty dates |
| `illion autofill --dir D [--ahead 7 \| --date DATE] [--refresh] [--contact URL]` | Draft answers from Wikimedia |
| `illion review --dir D [--addr 127.0.0.1:8090]` | Check and edit answers in your browser |
| `illion serve --dir D [--addr :8080] [--db illion.db] [--today DATE]` | Run the game |
| `illion report --dir D --db illion.db [--date DATE]` | Predicted vs actual tiers, source accuracy, missed answers |

## Project layout

```
cmd/illion/          the CLI
internal/content/    XML formats, validation, puzzles and reruns, pool scheduling
internal/match/      autocorrect (exact, then partial, then typo, with "did you mean")
internal/game/       rarity percentiles, tiers, player-data blending
internal/wiki/       Wikipedia / Wikidata / pageviews / clickstream client (cached, polite)
internal/autofill/   drafting answers files from questions.xml
internal/review/     the local review page
internal/report/     calibration report
internal/store/      SQLite guess log and question timers
internal/server/     game API and the embedded web UI (no build step)
illions/brazillion/  the sample game
```

## License

[GNU General Public License v3.0 or later](LICENSE). You can use, change and share this engine,
including for games you run publicly. If you distribute a modified version of the engine, share
its source under the same license. Your questions, answers and themes are your own.

See [ROADMAP.md](ROADMAP.md) for what's next.
