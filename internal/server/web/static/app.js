// The game client. No framework and no build step: the Go binary serves
// this file as-is. On a server, answers are judged by the server, which also
// keeps the real clock; this page only pauses its countdown while an answer
// is being checked, so players never lose time to the network. In a static
// export (data-mode="static") the same requests go to local.js instead.
(() => {
  'use strict';

  const app = document.getElementById('app');
  const params = new URLSearchParams(location.search);
  const state = { day: null, started: false, qIndex: 0, timer: null, deadline: 0, pausedAt: 0, busy: false };
  const local = document.body.dataset.mode === 'static' ? window.IllionLocal : null;

  // ---------------------------------------------------------------- text

  let S = {};
  try { S = JSON.parse(document.body.dataset.strings || '{}'); } catch { /* fall back to keys */ }
  const lang = document.documentElement.lang || undefined;

  // t('question_of', {i: 1, n: 3}) -> "Question 1 of 3"
  function t(key, vars) {
    let s = S[key] != null ? S[key] : key;
    for (const [k, v] of Object.entries(vars || {})) s = s.split(`{${k}}`).join(String(v));
    return s;
  }
  // tn('attempts_left', 2) picks attempts_left_one or attempts_left_other.
  const tn = (key, n, vars) => t(`${key}_${n === 1 ? 'one' : 'other'}`, { n, ...vars });
  const errText = (data) => (data && data.code && S[`err_${data.code}`] ? t(`err_${data.code}`) : (data && data.error) || t('err_generic'));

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
    app.replaceChildren(...nodes.filter(Boolean));
    window.scrollTo({ top: 0 });
  }

  // api('api/day') talks to the server - or, in a static export, to local.js.
  async function api(path, body) {
    if (local) return local.api(path, body);
    const opts = { credentials: 'same-origin', headers: { 'Content-Type': 'application/json' } };
    if (body) { opts.method = 'POST'; opts.body = JSON.stringify(body); }
    try {
      const res = await fetch(path, opts);
      const data = await res.json().catch(() => ({}));
      return { ok: res.ok, status: res.status, data };
    } catch {
      return { ok: false, status: 0, data: { code: 'offline' } };
    }
  }

  function toast(msg) {
    const el = document.getElementById('toast');
    el.textContent = msg;
    el.hidden = false;
    clearTimeout(toast.t);
    toast.t = setTimeout(() => { el.hidden = true; }, 2200);
  }

  function prettyDate(date) {
    const d = new Date(date + 'T12:00:00');
    return d.toLocaleDateString(lang, { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' });
  }

  const dayLink = (date) => `./?date=${encodeURIComponent(date)}`;
  const g = () => state.day.game;
  const tier = (id) => state.day.tiers.find((x) => x.id === id);
  const tierVar = (id) => (id ? `var(--tier-${id})` : null);
  const guessesFor = (qid) => state.day.guesses.filter((x) => x.question === qid);
  const validFor = (qid) => guessesFor(qid).filter((x) => x.outcome === 'match');
  const currentQ = () => state.day.questions[state.qIndex];
  const endLabel = (reason) => t({ timeout: 'end_timeout', skip: 'end_skip', attempts: 'end_attempts' }[reason] || 'end_none');

  function chip(x) {
    if (x.outcome === 'match') {
      const tt = tier(x.tier);
      return h('span', { class: 'chip', '--tier': tierVar(x.tier) }, `${tt ? tt.label : x.tier} · ${x.points}`);
    }
    return h('span', { class: 'chip miss' }, `${endLabel(x.outcome)} · 0`);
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
    const r = await api('api/day' + (date ? `?date=${encodeURIComponent(date)}` : ''));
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
      h('h1', {}, t('no_puzzle_title')),
      h('p', { class: 'muted' }, errText(data)),
      latest && h('a', { class: 'btn primary block', href: dayLink(latest), style: { textAlign: 'center', textDecoration: 'none' } },
        t('play_latest', { date: prettyDate(latest) }))));
  }

  // --------------------------------------------------------------- intro

  function ladder() {
    return h('ul', { class: 'ladder' },
      [...state.day.tiers].sort((a, b) => b.points - a.points).map((x) =>
        h('li', { '--tier': tierVar(x.id) },
          h('span', {}, `${x.emoji || ''} ${x.label}`),
          h('span', { class: 'pts' }, t('points_short', { n: x.points })))));
  }

  function rulesText() {
    const parts = [tn('rules_questions', state.day.questions.length), tn('rules_answer', g().answersPerQuestion)];
    parts.push(g().maxAttempts > 0 ? tn('rules_attempts', g().maxAttempts) : t('rules_unlimited'));
    if (g().timeLimit) parts.push(t('rules_timer', { n: g().timeLimit }));
    return parts.join(' ');
  }

  function buildHelp() {
    document.getElementById('help-body').replaceChildren(
      h('p', {}, rulesText()),
      h('p', { class: 'muted' }, t('help_typos')),
      ladder(),
      h('p', { class: 'muted small' }, t('help_elite')));
  }

  function renderIntro() {
    const d = state.day;
    render(h('div', { class: 'card stack' },
      h('div', { class: 'eyebrow' }, `#${d.number} · ${prettyDate(d.date)}`),
      d.rerun && h('div', { class: 'notice' }, t('rerun_day')),
      h('h1', {}, g().tagline || g().name),
      h('p', {}, rulesText()),
      ladder(),
      h('button', { class: 'btn primary block', type: 'button', onclick: () => { state.started = true; route(); } }, t('play'))));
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
      spellcheck: 'false', enterkeyhint: 'go', maxlength: '100', 'aria-label': t('your_answer'), placeholder: t('your_answer'),
    });
    const extra = h('div', { class: 'stack', 'aria-live': 'polite' }, message || null);
    const form = h('form', {
      class: 'guess-form',
      onsubmit: (e) => {
        e.preventDefault();
        const v = input.value.trim();
        if (v) submit({ input: v }, extra);
      },
    }, input, h('button', { class: 'btn primary', type: 'submit' }, t('submit')));

    const timerBox = g().timeLimit ? h('div', { class: 'stack' },
      h('div', { class: 'timer', role: 'progressbar', 'aria-label': t('time_left') }, h('div')),
      h('div', { class: 'muted small timer-label' }, '')) : null;

    let eyebrow = t('question_of', { i: state.qIndex + 1, n: d.questions.length });
    if (per > 1) eyebrow += ` · ${t('answers_progress', { got: got.length, n: per })}`;
    if (g().maxAttempts > 0) eyebrow += ` · ${tn('attempts_left', g().maxAttempts - q.attempts)}`;

    render(h('div', { class: 'card stack' },
      progressBar(),
      h('div', { class: 'eyebrow' }, eyebrow),
      q.fromNumber && h('div', { class: 'muted small' }, t('rerun_from', { n: q.fromNumber, date: prettyDate(q.fromDate) })),
      h('h2', { class: 'prompt' }, q.prompt),
      q.hint && h('p', { class: 'muted' }, q.hint),
      got.length > 0 && h('div', { class: 'choices' }, got.map((x) => h('span', {}, chip(x), ' ', x.display))),
      timerBox,
      form,
      attemptsLine(q),
      extra,
      h('button', { class: 'link-btn', type: 'button', onclick: () => submit({ giveUp: true }, extra) }, t('give_up'))));
    input.focus();
    startTimer(timerBox, extra);
  }

  // ---------------------------------------------------------------- timer

  async function startTimer(box, extra) {
    stopTimer();
    if (!g().timeLimit || !box) return;
    const q = currentQ();
    let remaining = q.remaining >= 0 ? q.remaining : g().timeLimit;
    const r = await api('api/start', { date: state.day.date, question: q.id });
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
      label.textContent = t('seconds_left', { n: Math.ceil(left / 1000) });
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
    const r = await api('api/guess', { date: d.date, question: q.id, ...body });
    state.busy = false;
    app.querySelectorAll('button, input').forEach((el) => { el.disabled = false; });
    resumeTimer();

    if (!r.ok) {
      if (r.status === 409) { stopTimer(); return load(); }
      extra.replaceChildren(h('div', { class: 'notice bad' }, errText(r.data)));
      return;
    }
    const res = r.data;
    const input = app.querySelector('input[name=answer]');
    if (res.outcome === 'ambiguous') {
      extra.replaceChildren(
        h('div', { class: 'notice' }, t('ambiguous', { input: res.input })),
        h('div', { class: 'choices' }, res.candidates.map((c) =>
          h('button', { class: 'btn', type: 'button', onclick: () => submit({ input: c }, extra) }, c))));
      return;
    }
    if (res.outcome === 'duplicate') {
      extra.replaceChildren(h('div', { class: 'notice' }, t('duplicate', { answer: res.display })));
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
        t('more_to_go', { answer: res.display, tier: res.tierLabel || res.tier, points: res.points, n: res.answersLeft })));
    }
    const left = res.attemptsLeft >= 0 ? tn('attempts_left', res.attemptsLeft) + '.' : t('try_again');
    const msg = res.outcome === 'wrong'
      ? [h('strong', {}, t('not_quite', { answer: res.display })), ' ', res.reason || '', ' ', left]
      : [h('strong', {}, t('not_on_list', { input: res.display })), ' ', left];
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
      const bt = tier(best.tier);
      body = h('div', { class: `result stack${bt && bt.elite ? ' elite' : ''}`, '--tier': tierVar(best.tier) },
        got.map((x) => {
          const xt = tier(x.tier);
          return h('div', { class: 'stack', '--tier': tierVar(x.tier) },
            h('div', {}, h('span', { class: 'chip big-chip' }, xt ? `${xt.emoji || ''} ${xt.label}` : x.tier)),
            h('div', { class: 'answer' }, x.display),
            x.corrected && h('div', { class: 'corrected' }, t('you_typed', { input: x.input })),
            x.note && h('div', { class: 'note' }, x.note));
        }),
        h('div', { class: 'points' }, `+${got.reduce((s, x) => s + x.points, 0)}`),
        q.attempts > got.length && h('div', { class: 'muted small' }, tn('after_tries', q.attempts)));
    } else {
      body = h('div', { class: 'result stack', '--tier': 'var(--bad)' },
        h('div', {}, h('span', { class: 'chip big-chip miss' }, endLabel(q.endReason))),
        h('div', { class: 'points' }, '+0'),
        h('div', { class: 'corrected' }, t('see_all_later')));
    }
    const next = d.finished
      ? h('button', { class: 'btn primary block', type: 'button', onclick: renderResults }, t('see_results'))
      : h('button', { class: 'btn primary block', type: 'button', onclick: route }, t('next_question'));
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
    const base = g().url ? g().url.replace(/\/?$/, '/') : location.origin + location.pathname;
    return [
      `${g().name} #${d.number}`,
      ...emojiLines(),
      `${d.score}/${d.maxScore}`,
      base + (d.date !== d.today ? `?date=${d.date}` : ''),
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
      toast(t('copied'));
    } catch {
      const ta = h('textarea', { style: { position: 'fixed', opacity: '0' } }, text);
      document.body.append(ta);
      ta.select();
      document.execCommand('copy');
      ta.remove();
      toast(t('copied'));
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
      h('div', {}, h('b', {}, dates.length), h('span', { class: 'muted small' }, t('stat_played'))),
      h('div', {}, h('b', {}, streak), h('span', { class: 'muted small' }, t('stat_streak'))),
      h('div', {}, h('b', {}, best), h('span', { class: 'muted small' }, t('stat_best'))));
  }

  async function archive() {
    const r = await api('api/days');
    if (!r.ok || r.data.length < 2) return null;
    const select = h('select', {
      'aria-label': t('play_another'),
      onchange: (e) => { if (e.target.value) location.href = dayLink(e.target.value); },
    }, h('option', { value: '' }, t('play_another')),
    r.data.filter((x) => x.date !== state.day.date).map((x) => h('option', { value: x.date }, `#${x.number} · ${prettyDate(x.date)}`)));
    return h('div', { class: 'card stack' }, h('div', { class: 'eyebrow' }, t('archive')), select);
  }

  async function renderResults() {
    stopTimer();
    const d = state.day;
    saveScore();
    const rows = h('ul', { class: 'rows' }, d.questions.map((q) => {
      const got = validFor(q.id);
      const wrong = q.attempts - got.length;
      return h('li', {},
        h('div', { class: 'q' }, q.prompt),
        got.length
          ? got.map((x) => h('div', { class: 'a' }, h('span', {}, x.display), chip(x)))
          : h('div', { class: 'a' }, h('span', { class: 'muted' }, '-'), chip({ outcome: q.endReason })),
        wrong > 0 && h('div', { class: 'muted small' }, tn('wrong_first', wrong)));
    }));
    render(
      h('div', { class: 'card stack' },
        h('div', { class: 'eyebrow', style: { textAlign: 'center' } }, `${g().name} #${d.number} · ${prettyDate(d.date)}`),
        h('div', { class: 'score' }, h('div', { class: 'num' }, d.score), h('div', { class: 'muted' }, t('out_of', { n: d.maxScore }))),
        h('div', { class: 'emoji-line', 'aria-hidden': 'true' }, emojiLines().join(' ')),
        d.provisional && h('div', { class: 'notice small' }, t('provisional')),
        d.settled && h('div', { class: 'notice small' }, t('settled')),
        h('div', { class: 'btn-row' },
          h('button', { class: 'btn primary', type: 'button', onclick: share }, t('share')),
          h('button', { class: 'btn', type: 'button', onclick: renderReveal }, t('see_all')))),
      h('div', { class: 'card' }, rows),
      h('div', { class: 'card' }, stats()));
    const arch = await archive();
    if (arch) app.append(arch);
  }

  // -------------------------------------------------------------- reveal

  async function renderReveal() {
    const d = state.day;
    const r = await api(`api/reveal?date=${d.date}`);
    if (!r.ok) return toast(t('reveal_error'));
    const back = h('button', { class: 'btn block', type: 'button', onclick: renderResults }, t('back_to_results'));
    const cards = r.data.questions.map((q) => h('div', { class: 'card stack' },
      h('h2', { class: 'prompt', style: { fontSize: '1.15rem' } }, q.prompt),
      h('div', { class: 'muted small' }, q.players
        ? tn('players_answered', q.players) + (d.playerData ? ` · ${t('tiers_adjust')}` : '')
        : t('no_players')),
      h('ul', { class: 'reveal-list' }, q.answers.map((a) => {
        const at = tier(a.tier);
        return h('li', { class: a.yours ? 'yours' : '' },
          h('span', { class: 'chip', '--tier': tierVar(a.tier) }, at ? at.label : a.tier),
          h('span', { class: 'nm' }, a.name, a.yours && h('span', { class: 'you' }, ` ← ${t('you')}`)),
          q.players > 0 && h('span', { class: 'pct' }, `${a.percent < 1 && a.percent > 0 ? '<1' : Math.round(a.percent)}%`),
          a.note && at && at.elite && h('div', { class: 'note', '--tier': tierVar(a.tier) }, a.note));
      })),
      q.wrong.length > 0 && h('details', {},
        h('summary', {}, t('common_wrong')),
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
