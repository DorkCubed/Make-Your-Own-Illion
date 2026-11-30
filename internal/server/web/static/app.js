// The game client. No framework and no build step: the Go binary serves
// this file as-is. All answers are judged by the server.
(() => {
  'use strict';

  const app = document.getElementById('app');
  const params = new URLSearchParams(location.search);
  const state = { day: null, started: false, qIndex: 0, timer: null, deadline: 0, busy: false };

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

  const tier = (id) => state.day.tiers.find((t) => t.id === id);
  const tierVar = (id) => (id ? `var(--tier-${id})` : null);
  const perQ = () => state.day.game.guessesPerQuestion;
  const guessesFor = (qid) => state.day.guesses.filter((g) => g.question === qid);

  function chip(g) {
    if (g.outcome === 'match') {
      const t = tier(g.tier);
      return h('span', { class: 'chip', '--tier': tierVar(g.tier) }, `${t ? t.label : g.tier} · ${g.points}`);
    }
    const label = { wrong: 'Wrong', nomatch: 'Not valid', timeout: "Time's up" }[g.outcome] || 'Miss';
    return h('span', { class: 'chip miss' }, `${label} · 0`);
  }

  // Per-viewer stats live in localStorage - a convenience only.
  const storeKey = () => `illion:${state.day.game.slug}:scores`;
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
    if (!state.started && d.guesses.length === 0) return renderIntro();
    state.qIndex = d.questions.findIndex((q) => guessesFor(q.id).length < perQ());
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
    const d = state.day;
    const n = d.questions.length;
    const g = perQ();
    const parts = [`${n} question${n === 1 ? '' : 's'}.`,
      g === 1 ? 'One answer each.' : `${g} answers each.`,
      'Any correct answer scores, but the rarer it is, the more it’s worth.'];
    if (d.game.timeLimit) parts.push(`You have ${d.game.timeLimit} seconds per question.`);
    return parts.join(' ');
  }

  function buildHelp() {
    const body = document.getElementById('help-body');
    body.replaceChildren(
      h('p', {}, rulesText()),
      h('p', { class: 'muted' }, 'Typos and partial names are fine: we’ll correct them to the full answer. If what you typed could mean more than one answer, we’ll ask which.'),
      ladder(),
      h('p', { class: 'muted small' }, 'Elite answers aren’t just rare: they’re the ones only real experts know, and there’s a good reason to know them.'));
  }

  function renderIntro() {
    const d = state.day;
    render(h('div', { class: 'card stack' },
      h('div', { class: 'eyebrow' }, `#${d.number} · ${prettyDate(d.date)}`),
      h('h1', {}, d.game.tagline || d.game.name),
      h('p', {}, rulesText()),
      ladder(),
      h('button', { class: 'btn primary block', type: 'button', onclick: () => { state.started = true; route(); } }, 'Play')));
  }

  // ------------------------------------------------------------ question

  function progressBar() {
    return h('div', { class: 'progress', 'aria-hidden': 'true' },
      state.day.questions.map((q, i) => {
        const gs = guessesFor(q.id);
        const best = gs.filter((g) => g.outcome === 'match').sort((a, b) => b.points - a.points)[0];
        if (gs.length >= perQ()) return h('span', { class: 'done', '--dot': best ? tierVar(best.tier) : 'var(--bad)' });
        return h('span', { class: i === state.qIndex ? 'current' : '' });
      }));
  }

  function renderQuestion(message) {
    const d = state.day;
    const q = d.questions[state.qIndex];
    const previous = guessesFor(q.id);
    const input = h('input', {
      type: 'text', name: 'answer', autocomplete: 'off', autocapitalize: 'off', autocorrect: 'off',
      spellcheck: 'false', enterkeyhint: 'go', maxlength: '100', 'aria-label': 'Your answer', placeholder: 'Your answer',
    });
    const button = h('button', { class: 'btn primary', type: 'submit' }, 'Submit');
    const extra = h('div', { class: 'stack' }, message || null);
    const form = h('form', {
      class: 'guess-form',
      onsubmit: (e) => {
        e.preventDefault();
        const v = input.value.trim();
        if (v) submit(v, false, extra);
      },
    }, input, button);

    const timerBox = d.game.timeLimit ? h('div', { class: 'stack' },
      h('div', { class: 'timer', role: 'progressbar', 'aria-label': 'Time left' }, h('div')),
      h('div', { class: 'muted small timer-label' }, '')) : null;

    render(h('div', { class: 'card stack' },
      progressBar(),
      h('div', { class: 'eyebrow' }, `Question ${state.qIndex + 1} of ${d.questions.length}` +
        (perQ() > 1 ? ` · answer ${previous.length + 1} of ${perQ()}` : '')),
      h('h2', { class: 'prompt' }, q.prompt),
      q.hint && h('p', { class: 'muted' }, q.hint),
      previous.length > 0 && h('div', { class: 'choices' }, previous.map((g) => h('span', {}, chip(g), ' ', g.display))),
      timerBox,
      form,
      extra));
    input.focus();
    startTimer(timerBox, extra);
  }

  function startTimer(box, extra) {
    stopTimer();
    const limit = state.day.game.timeLimit;
    if (!limit || !box) return;
    state.deadline = Date.now() + limit * 1000;
    const bar = box.querySelector('.timer');
    const fill = bar.firstChild;
    const label = box.querySelector('.timer-label');
    const tick = () => {
      const left = Math.max(0, state.deadline - Date.now());
      fill.style.width = `${(100 * left) / (limit * 1000)}%`;
      bar.classList.toggle('low', left < 5000);
      label.textContent = `${Math.ceil(left / 1000)}s left`;
      if (left <= 0) {
        stopTimer();
        submit('', true, extra);
      }
    };
    tick();
    state.timer = setInterval(tick, 100);
  }

  function stopTimer() {
    clearInterval(state.timer);
    state.timer = null;
  }

  async function submit(input, timedOut, extra) {
    if (state.busy) return;
    state.busy = true;
    app.querySelectorAll('button, input').forEach((el) => { el.disabled = true; });
    const d = state.day;
    const q = d.questions[state.qIndex];
    const r = await api('/api/guess', { date: d.date, question: q.id, input, timedOut });
    state.busy = false;
    app.querySelectorAll('button, input').forEach((el) => { el.disabled = false; });

    if (!r.ok) {
      if (r.status === 409) { stopTimer(); return load(); }
      extra.replaceChildren(h('div', { class: 'notice bad' }, r.data.error || 'Something went wrong.'));
      return;
    }
    const g = r.data;
    if (g.outcome === 'ambiguous') {
      extra.replaceChildren(
        h('div', { class: 'notice' }, `“${g.input}” could be more than one answer. Which did you mean?`),
        h('div', { class: 'choices' }, g.candidates.map((c) =>
          h('button', { class: 'btn', type: 'button', onclick: () => submit(c, false, extra) }, c))));
      return;
    }
    if (g.outcome === 'duplicate') {
      extra.replaceChildren(h('div', { class: 'notice' }, `You already said ${g.display}. Try another one!`));
      app.querySelector('input')?.select();
      return;
    }
    stopTimer();
    d.guesses.push(g);
    d.score = g.score;
    d.finished = g.finished;
    renderFeedback(g);
  }

  // ------------------------------------------------------------ feedback

  function renderFeedback(g) {
    const d = state.day;
    const q = d.questions[state.qIndex];
    const t = tier(g.tier);
    const left = perQ() - guessesFor(q.id).length;
    let body;
    if (g.outcome === 'match') {
      body = h('div', { class: `result stack${t && t.elite ? ' elite' : ''}`, '--tier': tierVar(g.tier) },
        h('div', {}, h('span', { class: 'chip big-chip' }, `${t ? `${t.emoji || ''} ${t.label}` : g.tier}`)),
        h('div', { class: 'answer' }, g.display),
        g.corrected && h('div', { class: 'corrected' }, `You typed “${g.input}”`),
        h('div', { class: 'points' }, `+${g.points}`),
        g.note && h('div', { class: 'note' }, g.note));
    } else {
      const title = { wrong: 'Not quite', nomatch: 'Not a valid answer', timeout: 'Time’s up' }[g.outcome];
      body = h('div', { class: 'result stack', '--tier': 'var(--bad)' },
        h('div', {}, h('span', { class: 'chip big-chip miss' }, title)),
        g.outcome !== 'timeout' && h('div', { class: 'answer' }, g.display),
        g.reason && h('div', { class: 'note' }, g.reason),
        g.outcome === 'nomatch' && h('div', { class: 'corrected' }, 'That’s not on our list for this question.'),
        h('div', { class: 'points' }, '+0'));
    }
    let next;
    if (left > 0) next = h('button', { class: 'btn primary block', type: 'button', onclick: () => renderQuestion() }, 'Answer again');
    else if (d.finished) next = h('button', { class: 'btn primary block', type: 'button', onclick: renderResults }, 'See results');
    else next = h('button', { class: 'btn primary block', type: 'button', onclick: route }, 'Next question');
    render(h('div', { class: 'card stack' }, progressBar(), body, next));
    next.focus();
  }

  // ------------------------------------------------------------- results

  function emojiFor(g) {
    if (g.outcome === 'match') return (tier(g.tier) || {}).emoji || '✅';
    return state.day.missEmoji || '❌';
  }

  function emojiLines() {
    const d = state.day;
    const lines = d.questions.map((q) => guessesFor(q.id).map(emojiFor).join(''));
    return perQ() === 1 ? [lines.join('')] : lines;
  }

  function shareText() {
    const d = state.day;
    const url = d.game.url || location.origin;
    return [
      `${d.game.name} #${d.number}`,
      ...emojiLines(),
      `${d.score}/${d.maxScore}`,
      url + (d.date !== d.today ? `/?date=${d.date}` : ''),
      d.game.hashtag,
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
    if (!scores[state.day.today]) day.setDate(day.getDate() - 1);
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
    const rows = h('ul', { class: 'rows' }, d.questions.map((q) =>
      h('li', {},
        h('div', { class: 'q' }, q.prompt),
        guessesFor(q.id).map((g) => h('div', { class: 'a' }, h('span', {}, g.outcome === 'timeout' ? '—' : g.display), chip(g))))));
    render(
      h('div', { class: 'card stack' },
        h('div', { class: 'eyebrow', style: { textAlign: 'center' } }, `${d.game.name} #${d.number} · ${prettyDate(d.date)}`),
        h('div', { class: 'score' }, h('div', { class: 'num' }, d.score), h('div', { class: 'muted' }, `out of ${d.maxScore}`)),
        h('div', { class: 'emoji-line', 'aria-hidden': 'true' }, emojiLines().join(' ')),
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
        ? `${q.players} player${q.players === 1 ? '' : 's'} answered${d.playerData ? ' · tiers adjust to what players actually say' : ''}`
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
