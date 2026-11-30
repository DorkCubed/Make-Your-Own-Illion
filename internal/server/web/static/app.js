// The game client. No framework and no build step: the Go binary serves
// this file as-is. All answers are judged by the server, which also keeps the
// real clock; this page only pauses its countdown while an answer is being
// checked, so players never lose time to the network.
(() => {
  'use strict';

  const app = document.getElementById('app');
  const params = new URLSearchParams(location.search);
  const state = { day: null, started: false, qIndex: 0, timer: null, deadline: 0, pausedAt: 0, busy: false };

  // ------------------------------------------------------------ helpers

  // h('div', {class: 'x', onclick: fn}, 'text', childNode, [more]) -> element
  function h(tag, attrs, ...children) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v == null || v === false) continue;
      if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
      else if (k === 'style' && typeof v === 'object') Object.assign(el.style, v);
      else if (k.startsWith('--')) el.style.setProperty(k, v);
      else el.setAttribute(k, v === true ? '' : v);
    }
    for (const c of children.flat(Infinity)) {
      if (c == null || c === false) continue;
      el.append(c instanceof Node ? c : document.createTextNode(String(c)));
    }
    return el;
  }

  function render(...nodes) {
    app.replaceChildren(...nodes);
    window.scrollTo({ top: 0 });
  }

  async function api(path, body) {
    const opts = { credentials: 'same-origin', headers: { 'Content-Type': 'application/json' } };
    if (body) { opts.method = 'POST'; opts.body = JSON.stringify(body); }
    try {
      const res = await fetch(path, opts);
      const data = await res.json().catch(() => ({}));
      return { ok: res.ok, status: res.status, data };
    } catch {
      return { ok: false, status: 0, data: { error: 'You seem to be offline.' } };
    }
  }

  function toast(msg) {
    const t = document.getElementById('toast');
    t.textContent = msg;
    t.hidden = false;
    clearTimeout(toast.t);
    toast.t = setTimeout(() => { t.hidden = true; }, 2200);
  }

  function prettyDate(date) {
    const d = new Date(date + 'T12:00:00');
    return d.toLocaleDateString(undefined, { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' });
  }

  const g = () => state.day.game;
  const tier = (id) => state.day.tiers.find((t) => t.id === id);
  const tierVar = (id) => (id ? `var(--tier-${id})` : null);
  const guessesFor = (qid) => state.day.guesses.filter((x) => x.question === qid);
  const validFor = (qid) => guessesFor(qid).filter((x) => x.outcome === 'match');
  const currentQ = () => state.day.questions[state.qIndex];
  const plural = (n, one, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

  const endLabels = { timeout: 'Time’s up', skip: 'Gave up', attempts: 'Out of attempts' };

  function chip(x) {
    if (x.outcome === 'match') {
      const t = tier(x.tier);
      return h('span', { class: 'chip', '--tier': tierVar(x.tier) }, `${t ? t.label : x.tier} · ${x.points}`);
    }
    return h('span', { class: 'chip miss' }, `${endLabels[x.outcome] || 'Miss'} · 0`);
  }

  // Per-viewer stats live in localStorage - a convenience only.
  const storeKey = () => `illion:${g().slug}:scores`;
  function readScores() {
    try { return JSON.parse(localStorage.getItem(storeKey()) || '{}'); } catch { return {}; }
  }
  function saveScore() {
    try {
      const s = readScores();
      s[state.day.date] = state.day.score;
      localStorage.setItem(storeKey(), JSON.stringify(s));
    } catch { /* private mode etc. */ }
  }

  // ------------------------------------------------------------- loading

  async function load() {
    const date = params.get('date');
    const r = await api('/api/day' + (date ? `?date=${encodeURIComponent(date)}` : ''));
    if (!r.ok) return renderNoPuzzle(r.data);
    state.day = r.data;
    document.title = `${r.data.game.name} #${r.data.number}`;
    buildHelp();
    route();
  }

  function route() {
    const d = state.day;
    if (d.finished) return renderResults();
    const anyProgress = d.questions.some((q) => q.ended || q.attempts > 0 || q.remaining >= 0);
    if (!state.started && !anyProgress) return renderIntro();
    state.qIndex = d.questions.findIndex((q) => !q.ended);
    renderQuestion();
  }

  function renderNoPuzzle(data) {
    const latest = data && data.latest;
    render(h('div', { class: 'card stack' },
      h('h1', {}, 'No puzzle here'),
      h('p', { class: 'muted' }, (data && data.error) || 'There is no puzzle for this day yet.'),
      latest && h('a', { class: 'btn primary block', href: `/?date=${latest}`, style: { textAlign: 'center', textDecoration: 'none' } },
        `Play the latest (${prettyDate(latest)})`)));
  }

  // --------------------------------------------------------------- intro

  function ladder() {
    return h('ul', { class: 'ladder' },
      [...state.day.tiers].sort((a, b) => b.points - a.points).map((t) =>
        h('li', { '--tier': tierVar(t.id) },
          h('span', {}, `${t.emoji || ''} ${t.label}`),
          h('span', { class: 'pts' }, `${t.points} pts`))));
  }

  function rulesText() {
    const n = state.day.questions.length;
    const per = g().answersPerQuestion;
    const parts = [`${plural(n, 'question')}.`,
      per === 1 ? 'Give one correct answer to each' : `Give ${per} correct answers to each`,
      '- the rarer the answer, the more it’s worth.'];
    parts.push(g().maxAttempts > 0
      ? `You get ${plural(g().maxAttempts, 'attempt')} per question.`
      : 'Wrong answers cost nothing: keep trying.');
    if (g().timeLimit) parts.push(`You have ${g().timeLimit} seconds per question (the clock stops while we check your answer).`);
    return parts.join(' ');
  }

  function buildHelp() {
    document.getElementById('help-body').replaceChildren(
      h('p', {}, rulesText()),
      h('p', { class: 'muted' }, 'Typos and partial names are fine: we’ll correct them to the full answer. If what you typed could mean more than one answer, we’ll ask which.'),
      ladder(),
      h('p', { class: 'muted small' }, 'Elite answers aren’t just rare: they’re the ones only real experts know, and there’s a good reason to know them.'));
  }

  function renderIntro() {
    const d = state.day;
    render(h('div', { class: 'card stack' },
      h('div', { class: 'eyebrow' }, `#${d.number} · ${prettyDate(d.date)}`),
      d.rerun && h('div', { class: 'notice' }, 'Rerun day: a fresh mix of questions from past puzzles.'),
      h('h1', {}, g().tagline || g().name),
      h('p', {}, rulesText()),
      ladder(),
      h('button', { class: 'btn primary block', type: 'button', onclick: () => { state.started = true; route(); } }, 'Play')));
  }

  // ------------------------------------------------------------ question

  function progressBar() {
    return h('div', { class: 'progress', 'aria-hidden': 'true' },
      state.day.questions.map((q, i) => {
        if (q.ended) {
          const best = validFor(q.id).sort((a, b) => b.points - a.points)[0];
          return h('span', { class: 'done', '--dot': best ? tierVar(best.tier) : 'var(--bad)' });
        }
        return h('span', { class: i === state.qIndex ? 'current' : '' });
      }));
  }

  function attemptsLine(q) {
    const tries = guessesFor(q.id).filter((x) => x.outcome === 'wrong' || x.outcome === 'nomatch');
    if (!tries.length) return null;
    return h('div', { class: 'tries' }, tries.map((x) => h('span', { class: 'try' }, x.display)));
  }

  function renderQuestion(message) {
    const d = state.day;
    const q = currentQ();
    const per = g().answersPerQuestion;
    const got = validFor(q.id);
    const input = h('input', {
      type: 'text', name: 'answer', autocomplete: 'off', autocapitalize: 'off', autocorrect: 'off',
      spellcheck: 'false', enterkeyhint: 'go', maxlength: '100', 'aria-label': 'Your answer', placeholder: 'Your answer',
    });
    const extra = h('div', { class: 'stack', 'aria-live': 'polite' }, message || null);
    const form = h('form', {
      class: 'guess-form',
      onsubmit: (e) => {
        e.preventDefault();
        const v = input.value.trim();
        if (v) submit({ input: v }, extra);
      },
    }, input, h('button', { class: 'btn primary', type: 'submit' }, 'Submit'));

    const timerBox = g().timeLimit ? h('div', { class: 'stack' },
      h('div', { class: 'timer', role: 'progressbar', 'aria-label': 'Time left' }, h('div')),
      h('div', { class: 'muted small timer-label' }, '')) : null;

    let eyebrow = `Question ${state.qIndex + 1} of ${d.questions.length}`;
    if (per > 1) eyebrow += ` · ${got.length} of ${per} answers`;
    if (g().maxAttempts > 0) eyebrow += ` · ${plural(g().maxAttempts - q.attempts, 'attempt')} left`;

    render(h('div', { class: 'card stack' },
      progressBar(),
      h('div', { class: 'eyebrow' }, eyebrow),
      q.fromNumber && h('div', { class: 'muted small' }, `Rerun from #${q.fromNumber} (${prettyDate(q.fromDate)})`),
      h('h2', { class: 'prompt' }, q.prompt),
      q.hint && h('p', { class: 'muted' }, q.hint),
      got.length > 0 && h('div', { class: 'choices' }, got.map((x) => h('span', {}, chip(x), ' ', x.display))),
      timerBox,
      form,
      attemptsLine(q),
      extra,
      h('button', { class: 'link-btn', type: 'button', onclick: () => submit({ giveUp: true }, extra) }, 'Give up on this question')));
    input.focus();
    startTimer(timerBox, extra);
  }

  // ---------------------------------------------------------------- timer

  async function startTimer(box, extra) {
    stopTimer();
    if (!g().timeLimit || !box) return;
    const q = currentQ();
    let remaining = q.remaining >= 0 ? q.remaining : g().timeLimit;
    const r = await api('/api/start', { date: state.day.date, question: q.id });
    if (r.ok && r.data.remaining >= 0) remaining = r.data.remaining;
    if (currentQ() !== q || !box.isConnected) return; // moved on meanwhile
    state.deadline = Date.now() + remaining * 1000;
    state.pausedAt = 0;
    const bar = box.querySelector('.timer');
    const fill = bar.firstChild;
    const label = box.querySelector('.timer-label');
    const limit = g().timeLimit * 1000;
    const tick = () => {
      if (state.pausedAt) return;
      const left = Math.max(0, state.deadline - Date.now());
      fill.style.width = `${Math.min(100, (100 * left) / limit)}%`;
      bar.classList.toggle('low', left < 5000);
      label.textContent = `${Math.ceil(left / 1000)}s left`;
      if (left <= 0) {
        stopTimer();
        submit({ timedOut: true }, extra);
      }
    };
    tick();
    state.timer = setInterval(tick, 100);
  }

  function stopTimer() {
    clearInterval(state.timer);
    state.timer = null;
  }

  // Checking an answer never costs time.
  function pauseTimer() { if (state.timer && !state.pausedAt) state.pausedAt = Date.now(); }
  function resumeTimer() {
    if (state.pausedAt) {
      state.deadline += Date.now() - state.pausedAt;
      state.pausedAt = 0;
    }
  }

  // ------------------------------------------------------------ submitting

  async function submit(body, extra) {
    if (state.busy) return;
    state.busy = true;
    pauseTimer();
    app.querySelectorAll('button, input').forEach((el) => { el.disabled = true; });
    const d = state.day;
    const q = currentQ();
    const r = await api('/api/guess', { date: d.date, question: q.id, ...body });
    state.busy = false;
    app.querySelectorAll('button, input').forEach((el) => { el.disabled = false; });
    resumeTimer();

    if (!r.ok) {
      if (r.status === 409) { stopTimer(); return load(); }
      extra.replaceChildren(h('div', { class: 'notice bad' }, r.data.error || 'Something went wrong.'));
      return;
    }
    const res = r.data;
    const input = app.querySelector('input[name=answer]');
    if (res.outcome === 'ambiguous') {
      extra.replaceChildren(
        h('div', { class: 'notice' }, `“${res.input}” could be more than one answer. Which did you mean?`),
        h('div', { class: 'choices' }, res.candidates.map((c) =>
          h('button', { class: 'btn', type: 'button', onclick: () => submit({ input: c }, extra) }, c))));
      return;
    }
    if (res.outcome === 'duplicate') {
      extra.replaceChildren(h('div', { class: 'notice' }, `You already said ${res.display}. Try another one!`));
      input?.select();
      return;
    }

    // Anything else was recorded.
    d.guesses.push(res);
    d.score = res.score;
    d.finished = res.finished;
    q.attempts = res.attempts;
    q.ended = res.questionEnded;
    q.endReason = res.endReason;

    if (q.ended) {
      stopTimer();
      return renderFeedback(q);
    }
    // Still going: say what happened and keep the clock running.
    if (res.outcome === 'match') {
      return renderQuestion(h('div', { class: 'notice good', '--tier': tierVar(res.tier) },
        `${res.display}: ${res.tierLabel || res.tier}, +${res.points}. ${res.answersLeft} more to go!`));
    }
    const left = res.attemptsLeft >= 0 ? ` ${plural(res.attemptsLeft, 'attempt')} left.` : ' Try again!';
    const msg = res.outcome === 'wrong'
      ? [h('strong', {}, `Not quite: ${res.display}. `), res.reason || '', left]
      : [h('strong', {}, `“${res.display}” isn’t on our list.`), left];
    extra.replaceChildren(h('div', { class: 'notice bad shake' }, msg));
    const tries = app.querySelector('.tries');
    const fresh = attemptsLine(q);
    if (tries) tries.replaceWith(fresh); else extra.before(fresh);
    if (input) { input.value = ''; input.focus(); }
  }

  // ------------------------------------------------------------ feedback

  function renderFeedback(q) {
    const d = state.day;
    const got = validFor(q.id);
    let body;
    if (got.length) {
      const best = got.reduce((a, b) => (b.points > a.points ? b : a));
      const t = tier(best.tier);
      body = h('div', { class: `result stack${t && t.elite ? ' elite' : ''}`, '--tier': tierVar(best.tier) },
        got.map((x) => {
          const xt = tier(x.tier);
          return h('div', { class: 'stack', '--tier': tierVar(x.tier) },
            h('div', {}, h('span', { class: 'chip big-chip' }, `${xt ? `${xt.emoji || ''} ${xt.label}` : x.tier}`)),
            h('div', { class: 'answer' }, x.display),
            x.corrected && h('div', { class: 'corrected' }, `You typed “${x.input}”`),
            x.note && h('div', { class: 'note' }, x.note));
        }),
        h('div', { class: 'points' }, `+${got.reduce((s, x) => s + x.points, 0)}`),
        q.attempts > got.length && h('div', { class: 'muted small' }, `after ${plural(q.attempts, 'try', 'tries')}`));
    } else {
      body = h('div', { class: 'result stack', '--tier': 'var(--bad)' },
        h('div', {}, h('span', { class: 'chip big-chip miss' }, endLabels[q.endReason] || 'No answer')),
        h('div', { class: 'points' }, '+0'),
        h('div', { class: 'corrected' }, 'You’ll see every answer at the end.'));
    }
    const next = d.finished
      ? h('button', { class: 'btn primary block', type: 'button', onclick: renderResults }, 'See results')
      : h('button', { class: 'btn primary block', type: 'button', onclick: route }, 'Next question');
    render(h('div', { class: 'card stack' }, progressBar(), body, next));
    next.focus();
  }

  // ------------------------------------------------------------- results

  function emojiLine(q) {
    const per = g().answersPerQuestion;
    const got = validFor(q.id).map((x) => (tier(x.tier) || {}).emoji || '✅');
    while (got.length < per) got.push(state.day.missEmoji || '❌');
    return got.join('');
  }

  function emojiLines() {
    const lines = state.day.questions.map(emojiLine);
    return g().answersPerQuestion === 1 ? [lines.join('')] : lines;
  }

  function shareText() {
    const d = state.day;
    const url = g().url || location.origin;
    return [
      `${g().name} #${d.number}`,
      ...emojiLines(),
      `${d.score}/${d.maxScore}`,
      url + (d.date !== d.today ? `/?date=${d.date}` : ''),
      g().hashtag,
    ].filter(Boolean).join('\n');
  }

  async function share() {
    const text = shareText();
    const touch = window.matchMedia && window.matchMedia('(pointer: coarse)').matches;
    if (navigator.share && touch) {
      try { await navigator.share({ text }); return; } catch (e) { if (e && e.name === 'AbortError') return; }
    }
    try {
      await navigator.clipboard.writeText(text);
      toast('Copied to clipboard');
    } catch {
      const ta = h('textarea', { style: { position: 'fixed', opacity: '0' } }, text);
      document.body.append(ta);
      ta.select();
      document.execCommand('copy');
      ta.remove();
      toast('Copied to clipboard');
    }
  }

  function stats() {
    const scores = readScores();
    const dates = Object.keys(scores).sort();
    let streak = 0;
    const day = new Date(state.day.today + 'T12:00:00');
    if (scores[state.day.today] == null) day.setDate(day.getDate() - 1);
    for (;;) {
      const key = day.toISOString().slice(0, 10);
      if (scores[key] == null) break;
      streak++;
      day.setDate(day.getDate() - 1);
    }
    const best = dates.reduce((m, k) => Math.max(m, scores[k]), 0);
    return h('div', { class: 'stats' },
      h('div', {}, h('b', {}, dates.length), h('span', { class: 'muted small' }, 'played')),
      h('div', {}, h('b', {}, streak), h('span', { class: 'muted small' }, 'day streak')),
      h('div', {}, h('b', {}, best), h('span', { class: 'muted small' }, 'best')));
  }

  async function archive() {
    const r = await api('/api/days');
    if (!r.ok || r.data.length < 2) return null;
    const select = h('select', {
      'aria-label': 'Play another day',
      onchange: (e) => { if (e.target.value) location.href = `/?date=${e.target.value}`; },
    }, h('option', { value: '' }, 'Play another day…'),
    r.data.filter((x) => x.date !== state.day.date).map((x) => h('option', { value: x.date }, `#${x.number} · ${prettyDate(x.date)}`)));
    return h('div', { class: 'card stack' }, h('div', { class: 'eyebrow' }, 'Archive'), select);
  }

  async function renderResults() {
    stopTimer();
    const d = state.day;
    saveScore();
    const rows = h('ul', { class: 'rows' }, d.questions.map((q) => {
      const got = validFor(q.id);
      const tries = q.attempts - got.length;
      return h('li', {},
        h('div', { class: 'q' }, q.prompt),
        got.length
          ? got.map((x) => h('div', { class: 'a' }, h('span', {}, x.display), chip(x)))
          : h('div', { class: 'a' }, h('span', { class: 'muted' }, '-'), chip({ outcome: q.endReason })),
        tries > 0 && h('div', { class: 'muted small' }, `${plural(tries, 'wrong guess', 'wrong guesses')} first`));
    }));
    render(
      h('div', { class: 'card stack' },
        h('div', { class: 'eyebrow', style: { textAlign: 'center' } }, `${g().name} #${d.number} · ${prettyDate(d.date)}`),
        h('div', { class: 'score' }, h('div', { class: 'num' }, d.score), h('div', { class: 'muted' }, `out of ${d.maxScore}`)),
        h('div', { class: 'emoji-line', 'aria-hidden': 'true' }, emojiLines().join(' ')),
        d.provisional && h('div', { class: 'notice small' }, 'Points are provisional: at midnight they’re recalculated from everyone’s answers, so early and late players are scored the same.'),
        d.settled && h('div', { class: 'notice small' }, 'Final points, settled from everyone’s answers on the day.'),
        h('div', { class: 'btn-row' },
          h('button', { class: 'btn primary', type: 'button', onclick: share }, 'Share'),
          h('button', { class: 'btn', type: 'button', onclick: renderReveal }, 'See all answers'))),
      h('div', { class: 'card' }, rows),
      h('div', { class: 'card' }, stats()));
    const arch = await archive();
    if (arch) app.append(arch);
  }

  // -------------------------------------------------------------- reveal

  async function renderReveal() {
    const d = state.day;
    const r = await api(`/api/reveal?date=${d.date}`);
    if (!r.ok) return toast(r.data.error || 'Could not load the answers');
    const back = h('button', { class: 'btn block', type: 'button', onclick: renderResults }, '← Back to results');
    const cards = r.data.questions.map((q) => h('div', { class: 'card stack' },
      h('h2', { class: 'prompt', style: { fontSize: '1.15rem' } }, q.prompt),
      h('div', { class: 'muted small' }, q.players
        ? `${plural(q.players, 'player')} answered${d.playerData ? ' · tiers adjust to what players actually say' : ''}`
        : 'No other players yet.'),
      h('ul', { class: 'reveal-list' }, q.answers.map((a) => {
        const t = tier(a.tier);
        return h('li', { class: a.yours ? 'yours' : '' },
          h('span', { class: 'chip', '--tier': tierVar(a.tier) }, t ? t.label : a.tier),
          h('span', { class: 'nm' }, a.name),
          q.players > 0 && h('span', { class: 'pct' }, `${a.percent < 1 && a.percent > 0 ? '<1' : Math.round(a.percent)}%`),
          a.note && t && t.elite && h('div', { class: 'note', '--tier': tierVar(a.tier) }, a.note));
      })),
      q.wrong.length > 0 && h('details', {},
        h('summary', {}, 'Common wrong answers'),
        h('ul', { class: 'reveal-list' }, q.wrong.map((w) =>
          h('li', {}, h('span', { class: 'nm' }, w.name), h('div', { class: 'note' }, w.reason)))))));
    render(back, ...cards);
  }

  // ---------------------------------------------------------------- boot

  document.getElementById('help-btn').addEventListener('click', () => {
    const dlg = document.getElementById('help');
    if (!state.day) return;
    if (dlg.showModal) dlg.showModal(); else dlg.setAttribute('open', '');
  });

  load();
})();
