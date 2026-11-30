// The in-browser engine for static exports (GitHub Pages and the like).
//
// There is no server, so this file answers the same requests the Go server
// would - api/day, api/start, api/guess, api/reveal, api/days - from the
// exported data/ files, keeping each player's progress in localStorage.
//
// The matcher below is a line-by-line port of internal/textnorm and
// internal/match. Both are checked against the same golden cases
// (internal/match/testdata/vectors.json), so a static game corrects typos
// exactly like the server does.
//
// Trade-off: the day's answers are in data/days/<date>.json, so a determined
// player can read them. Future days are never exported.
(function (root) {
  'use strict';

  // ------------------------------------------------------------ textnorm

  const SPECIAL = [['ß', 'ss'], ['æ', 'ae'], ['œ', 'oe'], ['ø', 'o'], ['đ', 'd'], ['ð', 'd'],
    ['ł', 'l'], ['þ', 'th'], ['ı', 'i'], ['ħ', 'h']];

  function fold(s) {
    let out = s.toLowerCase().normalize('NFKD').replace(/\p{Mn}/gu, '').normalize('NFC');
    for (const [a, b] of SPECIAL) out = out.split(a).join(b);
    return out;
  }

  function key(s) {
    s = fold(s).replace(/['’‘`´]/g, '').split('&').join(' and ');
    let out = '';
    let space = true;
    for (const ch of s) {
      if (/[\p{L}\p{Nd}]/u.test(ch)) {
        out += ch;
        space = false;
      } else if (!space) {
        out += ' ';
        space = true;
      }
    }
    out = out.trim();
    if (out.startsWith('the ') && out.length > 4) out = out.slice(4);
    return out;
  }

  const compact = (k) => k.split(' ').join('');
  const fields = (s) => s.split(' ').filter(Boolean);
  const byteLength = (s) => new TextEncoder().encode(s).length;
  const runes = (s) => Array.from(s);

  // --------------------------------------------------------------- match

  const STOPWORDS = new Set(['fc', 'cf', 'sc', 'ac', 'afc', 'cd', 'club', 'de', 'da', 'do', 'dos', 'das', 'del',
    'la', 'le', 'of', 'and', 'the', 'van', 'von', 'der']);

  function appendUnique(list, v) {
    if (!list.includes(v)) list.push(v);
    return list;
  }

  function tolerance(s) {
    const n = runes(s).length;
    if (n <= 4) return 0;
    if (n <= 7) return 1;
    if (n <= 11) return 2;
    return 3;
  }

  // Optimal-string-alignment distance, giving up once it exceeds limit.
  function distance(a, b, limit) {
    const ra = runes(a);
    const rb = runes(b);
    if (Math.abs(ra.length - rb.length) > limit) return limit + 1;
    let prev2 = new Array(rb.length + 1).fill(0);
    let prev = Array.from({ length: rb.length + 1 }, (_, j) => j);
    let cur = new Array(rb.length + 1).fill(0);
    for (let i = 1; i <= ra.length; i++) {
      cur[0] = i;
      let rowMin = cur[0];
      for (let j = 1; j <= rb.length; j++) {
        const cost = ra[i - 1] === rb[j - 1] ? 0 : 1;
        cur[j] = Math.min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + cost);
        if (i > 1 && j > 1 && ra[i - 1] === rb[j - 2] && ra[i - 2] === rb[j - 1]) {
          cur[j] = Math.min(cur[j], prev2[j - 2] + 1);
        }
        rowMin = Math.min(rowMin, cur[j]);
      }
      if (rowMin > limit) return limit + 1;
      [prev2, prev, cur] = [prev, cur, prev2];
    }
    return prev[rb.length];
  }

  // entries: [{id, name, aliases, wrong, reason}]
  class Matcher {
    constructor(entries) {
      this.entries = entries;
      this.keys = [];
      this.exact = new Map();
      entries.forEach((e, i) => {
        for (const s of [e.name, ...(e.aliases || [])]) {
          const full = key(s);
          if (!full) continue;
          const k = { entry: i, full, compact: compact(full), tokens: fields(full) };
          this.keys.push(k);
          this.exact.set(k.full, appendUnique(this.exact.get(k.full) || [], i));
          this.exact.set(k.compact, appendUnique(this.exact.get(k.compact) || [], i));
        }
      });
    }

    match(input) {
      const inp = key(input);
      if (!inp) return { kind: 'nomatch' };
      let hit = this.exact.get(inp);
      if (hit && hit.length) return this.decide(hit, inp, 'exact');
      hit = this.exact.get(compact(inp));
      if (hit && hit.length) return this.decide(hit, inp, 'exact');
      hit = this.partial(inp);
      if (hit.length) return this.decide(hit, inp, 'partial');
      hit = this.fuzzy(inp);
      if (hit.length) return this.decide(hit, inp, 'fuzzy');
      return { kind: 'nomatch' };
    }

    decide(hit, inp, via) {
      const valid = hit.filter((i) => !this.entries[i].wrong);
      const wrong = hit.filter((i) => this.entries[i].wrong);
      if (valid.length === 1) {
        const e = this.entries[valid[0]];
        return { kind: 'match', entry: e, via, corrected: inp !== key(e.name) };
      }
      if (valid.length > 1) return { kind: 'ambiguous', via, candidates: valid.map((i) => this.entries[i]) };
      const e = this.entries[wrong[0]];
      return { kind: 'wrong', entry: e, via, corrected: inp !== key(e.name) };
    }

    partial(inp) {
      const words = fields(inp).filter((w) => !STOPWORDS.has(w));
      if (!words.length || byteLength(words.join('')) < 3) return [];
      const hit = [];
      for (const k of this.keys) {
        if (k.tokens.length < words.length) continue;
        if (words.every((w) => k.tokens.includes(w))) appendUnique(hit, k.entry);
      }
      return hit;
    }

    fuzzy(inp) {
      if (runes(inp).length < 4) return [];
      const single = !inp.includes(' ');
      let best = -1;
      let hit = [];
      const consider = (entry, a, b) => {
        const limit = tolerance(b);
        if (limit === 0) return;
        const d = distance(a, b, limit);
        if (d > limit) return;
        if (best === -1 || d < best) {
          best = d;
          hit = [entry];
        } else if (d === best) {
          appendUnique(hit, entry);
        }
      };
      for (const k of this.keys) {
        consider(k.entry, inp, k.full);
        consider(k.entry, compact(inp), k.compact);
        if (single && k.tokens.length > 1) {
          k.tokens.forEach((tok, i) => {
            if (!STOPWORDS.has(tok)) consider(k.entry, inp, tok);
            if (i + 1 < k.tokens.length) consider(k.entry, inp, tok + k.tokens[i + 1]);
          });
        }
      }
      return hit;
    }
  }

  // ---------------------------------------------------------- the engine

  // Mirrors internal/server: a little slack plus a capped allowance per check.
  const TIMER_SLACK = 5000;
  const CHECK_ALLOWANCE = 2000;
  const MAX_CHECK_ALLOWANCE = 15000;

  const cache = { game: null, days: new Map() };

  async function getJSON(path) {
    const res = await fetch(path, { cache: 'no-cache' });
    if (!res.ok) throw Object.assign(new Error(`HTTP ${res.status}`), { status: res.status });
    return res.json();
  }

  async function game() {
    if (!cache.game) cache.game = await getJSON('data/game.json');
    return cache.game;
  }

  // Today in the game's timezone, as YYYY-MM-DD.
  function todayIn(tz) {
    try {
      return new Intl.DateTimeFormat('en-CA', { timeZone: tz, year: 'numeric', month: '2-digit', day: '2-digit' }).format(new Date());
    } catch {
      return new Date().toISOString().slice(0, 10);
    }
  }

  async function day(date) {
    if (!cache.days.has(date)) {
      const d = await getJSON(`data/days/${date}.json`);
      for (const q of d.questions) {
        q.matcher = new Matcher([
          ...q.answers.map((a) => ({ id: a.id, name: a.name, aliases: a.aliases })),
          ...q.wrong.map((w) => ({ id: w.id, name: w.name, aliases: w.aliases, wrong: true, reason: w.reason })),
        ]);
      }
      cache.days.set(date, d);
    }
    return cache.days.get(date);
  }

  function load(g, date) {
    try {
      const raw = JSON.parse(localStorage.getItem(`illion:${g.game.slug}:play:${date}`) || 'null');
      if (raw && Array.isArray(raw.guesses)) return { guesses: raw.guesses, starts: raw.starts || {} };
    } catch { /* storage blocked */ }
    return { guesses: [], starts: {} };
  }

  function save(g, date, st) {
    try { localStorage.setItem(`illion:${g.game.slug}:play:${date}`, JSON.stringify(st)); } catch { /* storage blocked */ }
  }

  function stateOf(guesses, qid, rules) {
    const st = { valid: 0, attempts: 0, ended: false, reason: '' };
    for (const x of guesses) {
      if (x.question !== qid) continue;
      if (x.outcome === 'match') { st.valid++; st.attempts++; }
      else if (x.outcome === 'wrong' || x.outcome === 'nomatch') st.attempts++;
      else if (x.outcome === 'timeout' || x.outcome === 'skip') { st.ended = true; st.reason = x.outcome; }
    }
    if (!st.ended && st.valid >= rules.answersPerQuestion) { st.ended = true; st.reason = 'answered'; }
    else if (!st.ended && rules.maxAttempts > 0 && st.attempts >= rules.maxAttempts) { st.ended = true; st.reason = 'attempts'; }
    return st;
  }

  const finished = (d, guesses, rules) => d.questions.every((q) => stateOf(guesses, q.id, rules).ended);
  const score = (guesses) => guesses.reduce((s, x) => s + (x.points || 0), 0);
  const deadline = (start, limit, attempts) =>
    start + limit * 1000 + TIMER_SLACK + Math.min(attempts * CHECK_ALLOWANCE, MAX_CHECK_ALLOWANCE);

  const ok = (data) => ({ ok: true, status: 200, data });
  const fail = (status, code, extra) => ({ ok: false, status, data: { code, ...extra } });

  // resolve picks the date (default today) and refuses anything not exported
  // or in the future.
  async function resolve(g, raw) {
    const today = todayIn(g.timezone);
    const playable = g.days.filter((x) => x.date <= today);
    const date = raw || today;
    if (date > today || !playable.some((x) => x.date === date)) {
      return { error: fail(404, 'no_puzzle', { latest: playable.length ? playable[0].date : '' }) };
    }
    return { date, today };
  }

  function progress(g, d, guesses, qid) {
    const rules = g.game;
    const st = stateOf(guesses, qid, rules);
    return {
      attempts: st.attempts,
      attemptsLeft: rules.maxAttempts > 0 ? Math.max(0, rules.maxAttempts - st.attempts) : -1,
      answersLeft: Math.max(0, rules.answersPerQuestion - st.valid),
      questionEnded: st.ended,
      endReason: st.reason,
      finished: finished(d, guesses, rules),
      score: score(guesses),
    };
  }

  async function apiDay(query) {
    const g = await game();
    const r = await resolve(g, query.get('date'));
    if (r.error) return r.error;
    const d = await day(r.date);
    const st = load(g, r.date);
    const rules = g.game;
    const best = Math.max(...g.tiers.map((x) => x.points));
    const now = Date.now();
    return ok({
      date: d.date, today: r.today, number: d.number, rerun: d.rerun,
      game: g.game, tiers: g.tiers, missEmoji: g.missEmoji,
      questions: d.questions.map((q) => {
        const s = stateOf(st.guesses, q.id, rules);
        const start = st.starts[q.id];
        return {
          id: q.id, prompt: q.prompt, hint: q.hint, fromDate: q.fromDate, fromNumber: q.fromNumber,
          ended: s.ended, endReason: s.reason, attempts: s.attempts,
          remaining: start && rules.timeLimit > 0 && !s.ended
            ? Math.max(0, (deadline(start, rules.timeLimit, s.attempts) - now - TIMER_SLACK) / 1000) : -1,
        };
      }),
      guesses: st.guesses,
      finished: finished(d, st.guesses, rules),
      score: score(st.guesses),
      maxScore: best * d.questions.length * rules.answersPerQuestion,
      playerData: false, provisional: false, settled: false,
    });
  }

  async function apiStart(body) {
    const g = await game();
    const r = await resolve(g, body.date);
    if (r.error) return r.error;
    const d = await day(r.date);
    if (!d.questions.some((q) => q.id === body.question)) return fail(400, 'generic');
    const rules = g.game;
    if (!rules.timeLimit) return ok({ remaining: -1 });
    const st = load(g, r.date);
    st.starts[body.question] = st.starts[body.question] || Date.now();
    save(g, r.date, st);
    const s = stateOf(st.guesses, body.question, rules);
    return ok({ remaining: Math.max(0, (deadline(st.starts[body.question], rules.timeLimit, s.attempts) - Date.now() - TIMER_SLACK) / 1000) });
  }

  async function apiGuess(body) {
    const g = await game();
    const r = await resolve(g, body.date);
    if (r.error) return r.error;
    const d = await day(r.date);
    const q = d.questions.find((x) => x.id === body.question);
    if (!q) return fail(400, 'generic');
    const rules = g.game;
    let input = String(body.input || '').trim();
    if (Array.from(input).length > 100) input = Array.from(input).slice(0, 100).join('');
    if (!input && !body.timedOut && !body.giveUp) return fail(400, 'empty');

    const st = load(g, r.date);
    const s = stateOf(st.guesses, q.id, rules);
    if (s.ended) return fail(409, 'question_over');
    const now = Date.now();
    let timedOut = !!body.timedOut;
    if (rules.timeLimit > 0 && !timedOut) {
      st.starts[q.id] = st.starts[q.id] || now;
      timedOut = now > deadline(st.starts[q.id], rules.timeLimit, s.attempts);
    }

    const g0 = { question: q.id, input, display: '', corrected: false, points: 0 };
    const res = q.matcher.match(input);
    let extra = {};
    if (timedOut) Object.assign(g0, { outcome: 'timeout', input: '' });
    else if (body.giveUp) Object.assign(g0, { outcome: 'skip', input: '' });
    else if (res.kind === 'ambiguous') {
      return ok({ outcome: 'ambiguous', input, candidates: res.candidates.map((c) => c.name), ...progress(g, d, st.guesses, q.id) });
    } else if (res.kind === 'match') {
      if (st.guesses.some((x) => x.question === q.id && x.answer === res.entry.id)) {
        return ok({ outcome: 'duplicate', input, display: res.entry.name, ...progress(g, d, st.guesses, q.id) });
      }
      const a = q.answers.find((x) => x.id === res.entry.id);
      const tier = g.tiers.find((x) => x.id === a.tier) || g.tiers[0];
      Object.assign(g0, { outcome: 'match', answer: a.id, display: a.name, corrected: res.corrected, tier: tier.id, points: tier.points, note: a.note || undefined });
      extra = { tierLabel: tier.label };
    } else if (res.kind === 'wrong') {
      Object.assign(g0, { outcome: 'wrong', answer: res.entry.id, display: res.entry.name, corrected: res.corrected, reason: res.entry.reason });
    } else {
      Object.assign(g0, { outcome: 'nomatch', display: input });
    }
    st.guesses.push(g0);
    save(g, r.date, st);
    return ok({ ...g0, ...extra, ...progress(g, d, st.guesses, q.id) });
  }

  async function apiReveal(query) {
    const g = await game();
    const r = await resolve(g, query.get('date'));
    if (r.error) return r.error;
    const d = await day(r.date);
    const st = load(g, r.date);
    if (r.date === r.today && !finished(d, st.guesses, g.game)) return fail(403, 'finish_first');
    const mine = new Set(st.guesses.filter((x) => x.outcome === 'match').map((x) => `${x.question}/${x.answer}`));
    const points = (id) => (g.tiers.find((x) => x.id === id) || { points: 0 }).points;
    return ok({
      date: r.date,
      questions: d.questions.map((q) => ({
        id: q.id, prompt: q.prompt, players: 0,
        answers: q.answers.map((a) => ({ name: a.name, tier: a.tier, points: points(a.tier), note: a.note, percent: 0, yours: mine.has(`${q.id}/${a.id}`) }))
          .sort((a, b) => b.points - a.points || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0)),
        wrong: q.wrong.map((w) => ({ name: w.name, reason: w.reason })),
      })),
    });
  }

  async function apiDays() {
    const g = await game();
    const today = todayIn(g.timezone);
    return ok(g.days.filter((x) => x.date <= today));
  }

  async function api(path, body) {
    const [route, qs] = path.split('?');
    const query = new URLSearchParams(qs || '');
    try {
      switch (route) {
        case 'api/day': return await apiDay(query);
        case 'api/start': return await apiStart(body || {});
        case 'api/guess': return await apiGuess(body || {});
        case 'api/reveal': return await apiReveal(query);
        case 'api/days': return await apiDays();
        default: return fail(404, 'generic');
      }
    } catch (e) {
      if (e && e.status === 404) return fail(404, 'no_puzzle', { latest: '' });
      return fail(0, 'offline');
    }
  }

  root.IllionLocal = { api, Matcher, key, fold, distance };
})(typeof window !== 'undefined' ? window : globalThis);
