# Roadmap

## ✅ Phase 0: Skeleton
- XML formats (`illion.xml`, `theme.xml`, `questions.xml`, `answers/<date>.xml`) with validation
- `illion new` scaffold, the Brazillion sample, a README that credits Krillion

## ✅ Phase 1: Playable
- Autocorrect: exact, then partial, then typos, plus "did you mean" when an input is ambiguous, and `<wrong>` answers with reasons
- Scoring by tier, with the guess limit enforced on the server
- `illion serve`: single binary, embedded UI, SQLite, reloads content when files change
- Results screen, spoiler-free **Share** button, full-answer reveal after finishing, streaks, archive
- Optional per-question timer

## ✅ Pulled forward
- `illion autofill` using Wikimedia pageviews (median monthly views), with redirects as aliases
- Elite suggestions from Wikidata sitelinks (obscure but notable)
- Player-data toggle that blends real answer counts with the Wikimedia estimate
- GitHub Actions: CI, plus a daily autofill that opens a review PR and an issue when the schedule runs dry
- `illion misses` report and a Dockerfile

## Phase 3: Better rarity
- **Wikipedia clickstream**: contextual popularity (clicks from "Pixar" to each film) instead of
  global popularity. This fixes answers like Vasco da Gama that rank high for reasons unrelated
  to the question.
- Pageviews summed across language editions (e.g. pt.wikipedia for Brazilian football)
- AI familiarity estimate ("what % of people would name X?") as an optional provider
- Reddit mention counts (official API, cached) and word-frequency lists for word questions
- Configurable weights for blending providers
- A per-question `curve` setting, so small answer sets still spread across tiers

## Phase 4: Self-calibration
- A report comparing predicted and actual tiers after each day, to tune provider weights
- An option to settle the day's scores at midnight with final player data

## Phase 5: Polish
- `illion review`: a local web UI for approving tiers instead of editing XML
- A question pool plus `illion schedule` to fill empty dates automatically
- Static export (e.g. for GitHub Pages), which trades hidden answers and player data for free hosting
- Multiple illions on one server, preview images for shared links, translations
