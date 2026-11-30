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

## Next
- **Optional AI familiarity source:** "what % of people would name X?", with an API key
- **Reddit mentions** (official API, cached) and **word-frequency lists** for word questions
- **Automatic weight tuning** from `illion report` correlations across many days
- **Static export** (e.g. GitHub Pages), which trades hidden answers and player data for free hosting
- **Multiple illions on one server,** preview images for shared links, translations
