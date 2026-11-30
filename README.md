# Make Your Own Illion

Build your own daily **rarity trivia game**. Each question has many correct answers, and the
rarer the answer you give, the more it scores. You write questions, illion works out which
answers are common and which are deep cuts from Wikipedia data, and it publishes a new game
every day.

The sample game, **Brazillion** ⚽, is about football.

> **Inspired by [Krillion](https://krillion.io).** This project is a fan-made engine. It isn't
> affiliated with Krillion or its creators and uses none of their name, artwork, wording or
> questions. If you build a game with it, please do the same: pick your own name and look, and
> write your own questions.

---

## Set up your own illion

### 1. Get the code and build it

You need [Go 1.26 or newer](https://go.dev/dl/) and git.

```sh
git clone https://github.com/dorkcubed/Make-Your-Own-Illion.git my-illion
cd my-illion
go build -o illion ./cmd/illion        # on Windows: go build -o illion.exe ./cmd/illion
```

Then put it in a repository of your own on GitHub. Make it **public** if you'll use GitHub
Pages, which is free only for public repositories. Make it **private** if you'll host the game
yourself, so nobody can read tomorrow's answers.

```sh
git remote set-url origin https://github.com/<you>/<your-repo>.git
git push -u origin HEAD
```

### 2. Run setup

```sh
./illion
```

The first run walks you through everything. Press Enter to accept a suggested answer; pressing
Enter all the way through gives you Brazillion on GitHub Pages. It asks:

1. **Where the game lives.** There are three choices:
   - **GitHub Pages:** free, with no server to run. The drawbacks are explained before you pick.
   - **Your own server, behind a reverse proxy** you already run, such as nginx or Caddy. Setup
     asks for the port.
   - **Your own server, with automatic HTTPS.** Setup asks for your domain, has you point a DNS
     A record at the server, checks that it resolves, and then gets a free Let's Encrypt
     certificate.
2. **Your game:** name, tagline, logo emoji, browser-tab icon, questions per day, seconds per
   question, timezone, language, and which language's Wikipedia decides rarity. You can keep
   Brazillion, edit it, or make a new illion.
3. **The admin page:** setup makes a secret link and a password. **Write them down**: they're
   shown only once.

Run `illion setup` again at any time to change the setup, make another illion, or get a new
admin password.

### 3a. If you chose GitHub Pages

Setup tells you the address, for example `https://<you>.github.io/<your-repo>/`. With one game,
that address is the game itself. If you make more games, each gets its own address
(`…/<your-repo>/<name>/`) and the main address lists them all. Then:

1. **Turn on Pages:** on github.com, open your repository's **Settings → Pages** and set
   **Source** to "GitHub Actions". Setup can do this for you if the
   [GitHub CLI](https://cli.github.com/) is installed.
2. **Allow write access:** in **Settings → Actions → General → Workflow permissions**, choose
   "Read and write permissions".
3. **Publish:** `git add -A && git commit -m "My illion" && git push`.

That's it. Every morning, the **GitHub Pages** workflow:

1. puts the next questions from your pool on today's date,
2. looks up their answers,
3. commits the result, and
4. publishes the site.

The workflow runs at 03:05 UTC, which is just after midnight in São Paulo. Edit the `cron` line in
`.github/workflows/pages.yml` to match your timezone.

To add or check questions, run `./illion start` and open the admin page it prints (a local
preview), then commit and push.

### 3b. If you're hosting it yourself

On a Linux server, after setup:

```sh
sudo ./illion service install
```

illion now runs in the background, starts on boot, and restarts if it stops. With automatic
HTTPS it uses ports 80 and 443 and renews its own certificate. Everything else happens on its
own:
- **Every hour** it makes sure today and tomorrow have questions with answers.
- **Logs** go to `data/illion.log`, capped at 10 MB with 3 old files kept, and to
  `journalctl -u illion`.
- **Backups:** if you said yes during setup, it pushes your questions and answers to your
  (private) git repository every hour.

Behind your own proxy, forward to the port you chose, and pass `X-Forwarded-Proto`. With Caddy:

```
play.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Not on Linux? Keep `./illion start` running (on Windows, add it to Task Scheduler).

### 4. Add questions

From the terminal:

```sh
./illion questions add
```

It asks for the question, an optional hint, and the valid answers, one per line. If an answer's
Wikipedia article has a different title, add it after a `|`, and add aliases after a second
`|`:

```
Question: Name a Pixar film
  > Toy Story
  > Up | Up (2009 film)
  > Cars | Cars (film) | Lightning McQueen
  >
```

Or in one line: `./illion questions add --prompt "Name a Pixar film" --answers "Toy Story; Up | Up (2009 film); Cars | Cars (film)"`.

The answers are looked up and given tiers straight away, so **there's nothing else to do**. New
questions go to the bottom of the pool, so everything already waiting is played first. When the
pool runs dry, illion replays a random mix of past questions; it's the same mix for every
player on a given day. `./illion questions list` shows what's waiting.

The **admin page** does the same from your browser, plus more:

| Tab | What it's for |
|---|---|
| Upcoming days / Past days | Check and edit any day's answers: tiers, aliases, notes, and wrong answers with reasons |
| Waiting pool | Everything not played yet, with the date it will probably be played |
| All questions | Every question, played or not |
| + Add question | Add a question; its answers are filled in automatically |

Lists show 20 rows per page and can be filtered.

### 5. Keys and secrets

- **API keys** go in **environment variables**, never in a file in the repository. That
  includes keys for your own rarity sources, such as Reddit or an AI model.
  - **On your own computer:** `export NAME=value`.
  - **On a server installed as a service:** add `NAME=value` lines to `/etc/illion/env`
    (readable only by root), then `sudo systemctl restart illion`.
- **`ILLION_CONTACT`:** set it to your site's address or an email, so Wikimedia can reach you
  about your traffic.
- **`data/`** holds the admin secrets, player data, the log and certificates. It is already
  git-ignored; keep it out of git.

### Updating illion

```sh
git pull                              # get the new version (your games are untouched)
go build -o illion ./cmd/illion
sudo systemctl restart illion         # self-hosted only
```

---

## How a game plays

- **Answering:** players get as many tries as they like until the clock runs out (set
  `maxAttempts` to limit them), and they can give up. Checking an answer never uses up time:
  the clock pauses while the server checks, and the server keeps the real time, so reloading
  doesn't help.
- **Autocorrect:** spelling slips and partial names are corrected, so `ronaldino` becomes
  Ronaldinho and `messi` becomes Lionel Messi. If an input fits several answers, the player is
  asked which one they meant. Known wrong answers explain themselves ("Co-hosting in 2030 - not
  yet!").
- **Sharing and reveal:** a spoiler-free **Share** button. After finishing, players see every
  answer, with notes and "% of players".
- **Settings** in `illion.xml`: tiers and points (the top tier is **Elite**), language (English,
  Brazilian Portuguese, Spanish, or your own wording for any line), and player data.
- **Looks:** `theme.xml` sets colours, fonts, the logo and tier emoji.
- **Link previews:** shared links get a preview image drawn from your theme.

## How rarity is decided

- **The rarity score:** each answer gets a *rarity*, the percentage of players who'd give a more
  popular answer. Tiers are bands of rarity (by default common 0, uncommon 50, rare 75, deep
  cut 90), so every question spreads across the tiers.
- **Where popularity comes from:**
  - **Wikipedia page views**, in any language. You can combine several, such as English and
    Portuguese.
  - **Clickstream:** how often readers click from the question's topic article to each answer.
  - **Your own sources**, such as Reddit or an AI model. See [examples/rarity](examples/rarity):
    a small program or web service receives the question as JSON and returns numbers, tiers or
    notes.
- **Elite:** answers that are obscure but covered by many languages' Wikipedias get suggested.
- **Player data** (optional): real answers gradually take over from the estimate, and each day's
  scores are settled at midnight so everyone is scored the same.
- **Report:** `illion report` shows how good the predictions were.

Human decisions always win: answers you mark *reviewed* keep their tier, and *locked* answers
never change.

## Cheating and your repository

Questions and answers are plain files in your repository:
- **Self-hosted:** keep the repository **private**. The server keeps today's answers to itself,
  and setup adds `.illion-self-hosted` so the GitHub Pages workflow stands down; the server is
  the only thing that writes.
- **GitHub Pages:** the repository and the site's files are public, so a determined player can
  find answers. That's the trade-off for free hosting, and setup explains it.

## Commands

| Command | |
|---|---|
| `illion` | First run: setup. Afterwards: start. |
| `illion setup` | Set up or change hosting, the admin page and your games |
| `illion start [--today DATE]` | Run everything setup configured |
| `illion questions add [--prompt … --answers …]` | Add a question; its answers are filled in automatically |
| `illion questions list` | The pool, oldest first |
| `illion service install \| uninstall \| status` | Run as a systemd service (Linux) |
| `illion maintain [--dir D]` | Prepare today and tomorrow now (the server and the Pages workflow do this daily) |
| `illion validate --dir D` | Check a game's files |
| `illion export --dir illions --out site` | Build the static site yourself |
| `illion report --dir D --db data/<game>.db --date DATE` | Predicted vs actual tiers, and answers players typed that matched nothing |
| `illion review --dir D` | Admin page on localhost, with no password (for your own computer) |
| `illion serve`, `autofill`, `schedule`, `new` | Lower-level tools, see `illion help` |

## Files

```
illions/<game>/
  illion.xml          name, rules, tiers, rarity sources, schedule, language
  theme.xml           colours, fonts, logo, favicon, tier emoji
  questions.xml       <day date="…"> blocks, plus the <pool> of questions waiting
  answers/<date>.xml  each day's answers (filled automatically, editable)
  answers/pool.xml    answers for pool questions, ready before they're scheduled
data/                 site.xml (admin secrets), databases, log, certificates - never committed
examples/rarity/      your own rarity sources: template, Reddit, Claude
```

## Developing illion itself

```sh
go test ./...                                            # Go tests
node --test internal/server/jstest/local.test.mjs        # the in-browser matcher vs. the Go one
```

See [ROADMAP.md](ROADMAP.md) for what's next.

## License

[GNU General Public License v3.0 or later](LICENSE). You can use, change and share this engine,
including for games you run publicly. If you distribute a modified version of the engine, share
its source under the same license. Your questions, answers and themes are your own.
