# Roadmap

## ✅ v0.1: Skeleton and playable game
- XML formats with validation, the `illion new` scaffold, and the Brazillion sample
- Autocorrect: exact, then partial, then typo, with "did you mean" and wrong answers with reasons
- Single-binary server, embedded UI, SQLite, share button, reveal, archive
- Autofill from Wikimedia pageviews, elite suggestions from sitelinks, a player-data toggle
- GitHub Actions: CI and a daily autofill PR

## ✅ v0.2: Better rarity, calibration, scheduling and review
- **Rules:** unlimited attempts by default (wrong answers mean "try again"), a give-up button,
  and an optional `maxAttempts`
- **Timer:** checking an answer never costs time; the clock is kept on the server with a capped
  network allowance
- **Tiers:** set by normalised rarity percentiles, so small and large questions both spread
  across the tiers
- **Rarity sources:** any Wikimedia project, weighted, with titles mapped through Wikidata
- **Clickstream:** popularity in context, streamed from the dump and cached per context
- **Curve:** dampens how top-heavy readership is compared with recall
- **Settling:** player data is settled at midnight, and archive plays don't count as player data
- **Report:** `illion report` compares predicted with actual tiers, ranks sources by
  correlation, and lists missed answers
- **Scheduling:** a `<pool>` plus `illion schedule`; empty dates rerun a repeatable random mix of
  past questions
- **Review:** `illion review`, a local page for checking and editing answers
- **License:** GPL-3.0-or-later

## ✅ v0.3: Polish and deployment
- **Static export:** `illion export`, with a JavaScript port of the matcher that runs in the
  browser and is parity-tested against Go on 1,467 inputs, plus a GitHub Pages workflow
- **Several games, one server:** `illion serve --dir illions` serves each at `/<name>/` with an
  index page, each game with its own database
- **Translations:** English, Brazilian Portuguese and Spanish, with per-line overrides in `illion.xml`
- **Link previews:** an image drawn from the theme, plus Open Graph and Twitter tags
- **Deployment:** a guide covering Pages and your own machine

## ✅ v0.4: Ready for real people
- **Setup:** `illion setup` walks through hosting and the admin secrets, and creates or edits
  games. Running `illion` for the first time starts it.
- **Self-hosting:** behind your own proxy, or automatic HTTPS from Let's Encrypt (after checking
  DNS), installed with `illion service install` (systemd). It keeps a size-limited log, and API
  keys stay in environment variables.
- **Hands-off questions:** `illion questions add` fills answers straight away; the pool is played
  oldest-first, short days catch leftovers, then reruns. The server prepares today and tomorrow
  every hour.
- **Admin page:** a secret link plus a password, rate-limited logins, tabs (upcoming, past,
  waiting pool, all questions, add), lists of 20, filtering, editing pool answers, and removing
  pool questions
- **Your own rarity sources:** hooks via a command, HTTP or Go. They return numbers, tiers or
  notes, with Reddit and Claude examples.
- **One writer at a time:** self-hosted games can push hourly to a private repo; Pages games
  are fully automated by one workflow (optional review PRs)
- **Favicon** setting; the Dockerfile was dropped in favour of the single binary as a service

## ✅ v0.4.1: Feel
- **Sounds:** small synthesized beeps for play, each question, the last seconds, right, wrong,
  "which one?", time up, the points counting up, Elite and finishing. A mute button is
  remembered, and muting also stops vibration.
- **Points count up** before the tier and its points are revealed. Elite answers get a burst.
- **The intro fits the game:** it counts the questions and the answers needed for each.
- **Transitions:** screens fade in, lists stagger, the timer pulses when time is low, and wrong
  answers shake. All of it respects "reduce motion".

## Next
- **Optional AI familiarity source:** "what % of people would name X?", with an API key
- **Reddit mentions** (official API, cached) and **word-frequency lists** for word questions
- **Automatic weight tuning** from `illion report` correlations across many days
- **Hiding answers in static exports:** answers could be stored hashed, at the cost of typo
  tolerance before the reveal
- **Per-result share images** ("I scored 245 on Brazillion #12")
