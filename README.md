# Make Your Own Illion

Build your own daily **rarity trivia game** in Go. Each question has many correct answers, and the
rarer the answer you give, the more it scores. You write the questions, `illion autofill` drafts
the answers and their rarity from Wikipedia readership data, you review the drafts, and one Go
binary serves the game.

The sample game, **Brazillion** ⚽, is about football.

> **Inspired by [Krillion](https://krillion.io).** This project is a fan-made engine. It isn't
> affiliated with Krillion or its creators and uses none of their name, artwork, wording or
> questions. If you build a game with it, please do the same: pick your own name and look, and
> write your own questions.

---

## Quick start

You need Go 1.26 or newer. With `GOTOOLCHAIN=auto`, the default, an older Go downloads it for you.

```sh
go run ./cmd/illion serve --dir illions/brazillion --today 2026-11-30
```

Open <http://localhost:8080>. `--today` pins the date so you can play the sample's first day.
Without it, you get today's puzzle, or an offer to play the latest one.

```sh
go install github.com/dorkcubed/Make-Your-Own-Illion/cmd/illion@latest   # puts `illion` on your PATH
```

## Make your own

```sh
illion new illions/planetillion --name Planetillion
illion autofill --dir illions/planetillion     # drafts answers/<today>.xml from Wikipedia
illion validate --dir illions/planetillion     # checks everything
illion serve    --dir illions/planetillion
```

An illion is a folder:

| File | What it's for |
|---|---|
| `illion.xml` | Name, rules (guesses per question, timer), tiers and points, and how rarity is decided |
| `theme.xml` | Colours (light and dark), fonts, logo, tier colours and share emoji |
| `questions.xml` | Your schedule: one `<day date="…">` per date, with its questions |
| `answers/<date>.xml` | The valid answers for each day, drafted by `autofill` and reviewed by you |

### questions.xml

```xml
<questions>
  <day date="2026-12-02">
    <question id="wc-managers">
      <prompt>Name a manager who won the men's World Cup with Brazil</prompt>
      <hint>1958 to 2002.</hint>
      <candidates>
        <candidate aliases="Scolari|Felipão">Luiz Felipe Scolari</candidate>
        <candidate>Mário Zagallo</candidate>
        <!-- wiki="…" when the best article has a different title -->
        <candidate wiki="1962 FIFA World Cup final">Czechoslovakia</candidate>
      </candidates>
      <!-- or pull a whole category: -->
      <source kind="wikipedia-category" name="Category:Some category"/>
    </question>
  </day>
</questions>
```

Choose each candidate's `wiki` article for **what it means in this question**. For "a country
Brazil beat in a final", the article about that final says far more about the answer than the
article about the country does.

### answers/&lt;date&gt;.xml

```xml
<question id="ballon-dor">
  <answer id="lev-yashin" tier="elite" share="0.005" reviewed="true">
    <name>Lev Yashin</name>
    <alias>Yashin</alias>
    <wiki>Lev Yashin</wiki>
    <signals views="…" sitelinks="…"/>   <!-- what autofill measured -->
    <note>The only goalkeeper ever to win it (1963).</note>
  </answer>
  <wrong reason="Never won it - his best finish was third."><name>Neymar</name></wrong>
</question>
```

- `tier`: which band the answer is in. You can always change it.
- `share`: the estimated fraction of players who'd give this answer.
- `reviewed="true"`: you've checked it. Autofill still updates its signals but never changes its tier.
- `locked="true"`: frozen. Neither autofill nor player data changes it.
- `<note>`: shown when someone finds the answer. Give every elite answer one.
- `<wrong>`: a common wrong answer and the reason it's wrong. Players learn something instead of
  just seeing "wrong". It also stops autocorrect from turning "North Korea" into "South Korea".

You can also skip autofill and write the whole file by hand: the first two Brazillion days are written that way.

## How rarity is decided

**1. Wikimedia pageviews (the default).** For each answer, autofill fetches the median monthly
pageviews of its Wikipedia article over the last 12 months. The median ignores one-off spikes,
such as a transfer saga. An answer's share is its pageviews divided by the total for all of the
question's answers. Each answer lands in the first tier whose `minShare` its share reaches:

| Tier | Points | Share of players |
|---|---|---|
| Common | 10 | ≥ 6% |
| Uncommon | 30 | ≥ 2% |
| Rare | 60 | ≥ 0.7% |
| Deep Cut | 85 | below that |
| **Elite** | 100 | chosen for merit, see below |

**2. Elite is not "the rarest".** An elite answer should be obscure *and* worth knowing. Autofill
suggests answers whose share is at or below the elite tier's `maxShare` but which many language
editions of Wikipedia cover (Wikidata sitelinks). Those answers are globally notable, just not
much read about right now. The `max` setting caps how many each question can have. You decide in
review: by design, the elite tier takes human judgement.

**3. Player data (a toggle).** Set `<playerData enabled="true">` and real answers start moving
tiers once `minPlayers` people have answered a question:

```
share = (priorWeight × wikimedia_share + times_said) / (priorWeight + total_answers)
```

At first the Wikimedia estimate dominates; as players pile up, what they actually say takes
over. Player data can knock an answer out of elite (too many people knew it) but can't put one
in, because elite needs merit. Locked answers never move.

## Autocorrect

The matcher tries these in order:

1. **Exact**, ignoring case, accents, punctuation, spacing and a leading "the": `kaka` → Kaká,
   `vanbasten` → Marco van Basten. Typing a valid answer exactly always counts as that answer,
   so "Austria" is never "corrected" to "Australia".
2. **Partial**: every word you typed is a whole word of exactly one answer, so `messi` → Lionel Messi.
3. **Typos**: longer names allow more slips, so `ronaldino` → Ronaldinho.

If the input fits several answers, as `Ronaldo` does on the Ballon d'Or question, the player is
asked which one they meant, and that question doesn't use up a guess. The answer you're credited
with is always shown ("You typed 'yashin'").

## Theme

`theme.xml` controls the look: hex colours for light and dark mode, CSS font stacks plus an
optional `https://` font stylesheet, a logo (an emoji, or an image in the folder), and each
tier's colour and share emoji. Values that aren't valid hex colours or plain font names are
ignored, so a typo can't break the page.

## Sharing

The results screen has a **Share** button. On phones it opens the share sheet; elsewhere it
copies the text. The text never gives away answers:

```
Brazillion #1
🏆❌🏆
200/300
https://your-site.example
#Brazillion
```

## GitHub Actions

| Workflow | When | What |
|---|---|---|
| `ci.yml` | Every push and PR | `go vet`, `go test`, and `illion validate` on every folder under `illions/`. Problems appear as annotations on the file. |
| `daily-autofill.yml` | Daily at 06:17 UTC, or by hand | Drafts answers for the next 7 days of questions, then opens a **"Review drafted answers"** PR with a checklist. If today or tomorrow has no questions, it opens an issue. |

To let the daily workflow open pull requests, go to **Settings → Actions → General → Workflow
permissions**, choose "Read and write permissions", and tick "Allow GitHub Actions to create and
approve pull requests". PRs opened with the default token don't trigger CI; to fix that, use a
fine-grained token or a GitHub App token in the `create-pull-request` step.

The workflow uses your repository's URL as the contact in its Wikimedia User-Agent. When you run
autofill yourself, pass `--contact` or set `ILLION_CONTACT` to a URL or email that you own
([Wikimedia's User-Agent policy](https://meta.wikimedia.org/wiki/User-Agent_policy)).

## Deploying

`illion serve` is a single binary with the web page built in. It stores guesses in SQLite (pure
Go, no cgo needed). Keep that file on persistent storage.

```sh
docker build -t brazillion .
docker run -p 8080:8080 -v illion-data:/data brazillion
```

The server listens on `$PORT` when it's set, and reloads your XML when the files change, so new
days go live without a restart. "Today" is decided in your illion's `timezone`. Future days are
never served, and the full answer list is only revealed after you finish (or once the day is over).

## Commands

| Command | |
|---|---|
| `illion new <dir> --name X` | Start a new illion |
| `illion validate --dir D [--strict] [--today DATE]` | Check every file (alias: `lint`) |
| `illion autofill --dir D [--ahead 7 \| --date DATE] [--refresh] [--contact URL]` | Draft answers from Wikipedia |
| `illion serve --dir D [--addr :8080] [--db illion.db] [--today DATE]` | Run the game |
| `illion misses --db illion.db --date DATE` | The most common answers that matched nothing: usually a missing alias or a forgotten answer |

## Project layout

```
cmd/illion/          the CLI
internal/content/    XML formats, loading, validation
internal/match/      autocorrect (exact → partial → typo, with "did you mean")
internal/game/       tiers, player-data blending, building a playable day
internal/wiki/       Wikipedia / Wikidata / pageviews client (cached, polite)
internal/autofill/   drafting answers files from questions.xml
internal/store/      SQLite guess log
internal/server/     HTTP API + the embedded web UI (no build step)
illions/brazillion/  the sample game
```

See [ROADMAP.md](ROADMAP.md) for what's next.
