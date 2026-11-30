// The game client. No framework and no build step: the Go binary serves
// this file as-is. On a server, answers are judged by the server, which also
// keeps the real clock; this page only pauses its countdown while an answer
// is being checked, so players never lose time to the network. In a static
// export (data-mode="static") the same requests go to local.js instead.
(() => {
  'use strict';

  const app = document.getElementById('app');
  const params = new URLSearchParams(location.search);
  const state = { day: null, started: false, qIndex: 0, timer: null, deadline: 0, pausedAt: 0, busy: false, lastSecond: null };
  const local = document.body.dataset.mode === 'static' ? window.IllionLocal : null;
  const reducedMotion = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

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

  // --------------------------------------------------------------- sound
  // Little synthesized beeps (Web Audio) - no audio files to download or
  // license. Everything goes through play(), which does nothing when muted.

  const sound = (() => {
    let ctx = null;
    let muted = false;
    try { muted = localStorage.getItem('illion:muted') === '1'; } catch { /* storage blocked */ }

    function audio() {
      if (!ctx) {
        const AC = window.AudioContext || window.webkitAudioContext;
        if (!AC) return null;
        ctx = new AC();
      }
      if (ctx.state === 'suspended') ctx.resume();
      return ctx;
    }

    // tone plays one note: frequency (Hz), when (s from now), length (s).
    function tone(freq, when, length, { type = 'sine', gain = 0.1, slide = 1 } = {}) {
      const c = audio();
      if (!c) return;
      const t0 = c.currentTime + when;
      const osc = c.createOscillator();
      const amp = c.createGain();
      osc.type = type;
      osc.frequency.setValueAtTime(freq, t0);
      if (slide !== 1) osc.frequency.exponentialRampToValueAtTime(freq * slide, t0 + length);
      amp.gain.setValueAtTime(0.0001, t0);
      amp.gain.exponentialRampToValueAtTime(gain, t0 + 0.012);
      amp.gain.exponentialRampToValueAtTime(0.0001, t0 + length);
      osc.connect(amp).connect(c.destination);
      osc.start(t0);
      osc.stop(t0 + length + 0.03);
    }
    const play = (fn) => { if (!muted) { try { fn(); } catch { /* audio unavailable */ } } };
    const notes = (freqs, gap, length, opts) => freqs.forEach((f, i) => tone(f, i * gap, length, opts));

    return {
      get muted() { return muted; },
      setMuted(m) {
        muted = m;
        try { localStorage.setItem('illion:muted', m ? '1' : '0'); } catch { /* storage blocked */ }
      },
      // Browsers only allow sound after a click; call this from one.
      unlock() { if (!muted) audio(); },
      start: () => play(() => notes([523, 659, 784], 0.08, 0.16, { type: 'triangle', gain: 0.09 })),
      question: () => play(() => tone(880, 0, 0.07, { gain: 0.05 })),
      tick: (urgent) => play(() => tone(urgent ? 1320 : 990, 0, 0.045, { type: 'square', gain: urgent ? 0.045 : 0.03 })),
      wrong: () => play(() => { tone(200, 0, 0.22, { type: 'sawtooth', gain: 0.05, slide: 0.75 }); tone(150, 0.02, 0.2, { type: 'square', gain: 0.03, slide: 0.8 }); }),
      ambiguous: () => play(() => notes([587, 784], 0.1, 0.12, { type: 'triangle', gain: 0.07 })),
      duplicate: () => play(() => notes([523, 523], 0.09, 0.06, { gain: 0.05 })),
      timeout: () => play(() => notes([523, 392, 262], 0.12, 0.22, { type: 'triangle', gain: 0.08 })),
      skip: () => play(() => tone(330, 0, 0.18, { type: 'triangle', gain: 0.06, slide: 0.7 })),
      count: (step, when = 0) => play(() => tone(600 + step * 45, when, 0.035, { type: 'square', gain: 0.025 })),
      // rank: 0 = most common tier ... higher = rarer, for a bigger fanfare.
      correct: (rank) => play(() => notes([523, 659, 784, 1047, 1319].slice(0, 2 + Math.min(rank, 3)), 0.07, 0.2, { type: 'triangle', gain: 0.08 })),
      elite: () => play(() => {
        notes([784, 988, 1175, 1568], 0.075, 0.3, { type: 'triangle', gain: 0.08 });
        notes([2093, 2637], 0.08, 0.25, { gain: 0.03 });
      }),
      finish: () => play(() => notes([392, 523, 659, 784, 1047], 0.08, 0.45, { gain: 0.07 })),
      click: () => play(() => tone(1200, 0, 0.03, { type: 'square', gain: 0.02 })),
    };
  })();

  // A short buzz on phones that support it (and only when sound is on).
  const buzz = (ms) => { if (!sound.muted && navigator.vibrate && navigator.userActivation?.hasBeenActive !== false) { try { navigator.vibrate(ms); } catch { /* not allowed */ } } };

  function setupMute() {
    const btn = document.getElementById('mute-btn');
    if (!btn) return;
    const paint = () => {
      btn.textContent = sound.muted ? '🔇' : '🔊';
      btn.setAttribute('aria-pressed', String(sound.muted));
      btn.setAttribute('aria-label', sound.muted ? t('unmute') : t('mute'));
      btn.title = btn.getAttribute('aria-label');
    };
    btn.addEventListener('click', () => {
      sound.setMuted(!sound.muted);
      paint();
      sound.unlock();
      sound.click();
    });
    paint();
  }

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

  // render swaps the screen, with a short entrance animation.
  function render(...nodes) {
    const kept = nodes.filter(Boolean);
    kept.forEach((n, i) => {
      if (n.classList) {
        n.classList.add('enter');
        n.style.setProperty('--delay', `${i * 60}ms`);
      }
    });
    app.replaceChildren(...kept);
    window.scrollTo({ top: 0, behavior: reducedMotion ? 'auto' : 'smooth' });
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
    el.classList.remove('show');
    void el.offsetWidth; // restart the animation
    el.classList.add('show');
    clearTimeout(toast.t);
    toast.t = setTimeout(() => { el.hidden = true; }, 2200);
  }

  function prettyDate(date) {
    const d = new Date(date + 'T12:00:00');
    return d.toLocaleDateString(lang, { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' });
  }

  // countUp animates a number from 0 to `to` in el, ticking as it goes,
  // then calls done. Instant when the player prefers reduced motion.
  function countUp(el, to, { prefix = '', duration = 700, ticks = true, done } = {}) {
    if (reducedMotion || to <= 0) {
      el.textContent = `${prefix}${to}`;
      if (done) done();
      return;
    }
    const start = performance.now();
    let shown = -1;
    // The ticks are scheduled on the audio clock up front, matching the
    // eased count, so they keep their rhythm even if frames are dropped.
    if (ticks) {
      const n = Math.min(10, to);
      for (let k = 1; k <= n; k++) {
        const p = 1 - Math.cbrt(1 - k / n); // when the eased count passes k/n
        sound.count(k - 1, (p * duration) / 1000);
      }
    }
    const frame = (now) => {
      const p = Math.min(1, (now - start) / duration);
      const v = Math.round(to * (1 - Math.pow(1 - p, 3))); // ease out
      if (v !== shown) {
        shown = v;
        el.textContent = `${prefix}${v}`;
      }
      if (p < 1) requestAnimationFrame(frame);
      else if (done) done();
    };
    el.textContent = `${prefix}0`;
    requestAnimationFrame(frame);
  }

  // burst throws a few emoji out from an element (elite celebrations).
  function burst(host, emoji) {
    if (reducedMotion || !host) return;
    for (let i = 0; i < 14; i++) {
      const angle = (Math.PI * 2 * i) / 14 + Math.random() * 0.4;
      const dist = 70 + Math.random() * 70;
      const p = h('span', {
        class: 'particle', 'aria-hidden': 'true',
        '--dx': `${Math.cos(angle) * dist}px`, '--dy': `${Math.sin(angle) * dist - 20}px`, '--spin': `${Math.random() * 360 - 180}deg`,
      }, emoji);
      host.append(p);
      setTimeout(() => p.remove(), 1100);
    }
  }

  const dayLink = (date) => `./?date=${encodeURIComponent(date)}`;
  const g = () => state.day.game;
  const tier = (id) => state.day.tiers.find((x) => x.id === id);
  const tierVar = (id) => (id ? `var(--tier-${id})` : null);
  // tierRank: 0 for the most common tier, higher for rarer ones.
  const tierRank = (id) => {
    const sorted = [...state.day.tiers].sort((a, b) => a.points - b.points);
    return Math.max(0, sorted.findIndex((x) => x.id === id));
  };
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
    if (d.finished) return renderResults(false);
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
      [...state.day.tiers].sort((a, b) => b.points - a.points).map((x, i) =>
        h('li', { '--tier': tierVar(x.id), '--i': i },
          h('span', {}, `${x.emoji || ''} ${x.label}`),
          h('span', { class: 'pts' }, t('points_short', { n: x.points })))));
  }

  // rulesText describes today's game - the number of questions and answers
  // come from the day itself, so a short day reads naturally too.
  function rulesText() {
    const n = state.day.questions.length;
    const k = g().answersPerQuestion;
    const parts = [t(`rules_intro_${n === 1 ? '1' : 'n'}_${k === 1 ? '1' : 'n'}`, { n, k }), t('rules_rarer')];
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
    const play = h('button', { class: 'btn primary block big', type: 'button', onclick: () => {
      sound.unlock();
      sound.start();
      state.started = true;
      route();
    } }, t('play'));
    render(h('div', { class: 'card stack' },
      h('div', { class: 'eyebrow' }, `#${d.number} · ${prettyDate(d.date)}`),
      d.rerun && h('div', { class: 'notice' }, t('rerun_day')),
      h('h1', {}, g().tagline || g().name),
      h('p', {}, rulesText()),
      ladder(),
      play));
    play.focus({ preventScroll: true });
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
        else { input.classList.remove('shake'); void input.offsetWidth; input.classList.add('shake'); }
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
    input.focus({ preventScroll: true });
    if (!message) sound.question();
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
    state.lastSecond = null;
    const bar = box.querySelector('.timer');
    const fill = bar.firstChild;
    const label = box.querySelector('.timer-label');
    const limit = g().timeLimit * 1000;
    const tick = () => {
      if (state.pausedAt) return;
      const left = Math.max(0, state.deadline - Date.now());
      const secs = Math.ceil(left / 1000);
      fill.style.width = `${Math.min(100, (100 * left) / limit)}%`;
      bar.classList.toggle('low', left < 5000);
      label.textContent = t('seconds_left', { n: secs });
      // Tick-tock for the last five seconds, more urgent for the last three.
      if (secs !== state.lastSecond) {
        if (state.lastSecond !== null && secs <= 5 && secs > 0) sound.tick(secs <= 3);
        state.lastSecond = secs;
      }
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
    app.classList.add('checking');
    const d = state.day;
    const q = currentQ();
    const r = await api('api/guess', { date: d.date, question: q.id, ...body });
    state.busy = false;
    app.classList.remove('checking');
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
      sound.ambiguous();
      extra.replaceChildren(
        h('div', { class: 'notice pop' }, t('ambiguous', { input: res.input })),
        h('div', { class: 'choices' }, res.candidates.map((c) =>
          h('button', { class: 'btn', type: 'button', onclick: () => submit({ input: c }, extra) }, c))));
      return;
    }
    if (res.outcome === 'duplicate') {
      sound.duplicate();
      extra.replaceChildren(h('div', { class: 'notice pop' }, t('duplicate', { answer: res.display })));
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
      sound.correct(tierRank(res.tier));
      return renderQuestion(h('div', { class: 'notice good pop', '--tier': tierVar(res.tier) },
        t('more_to_go', { answer: res.display, tier: res.tierLabel || res.tier, points: res.points, n: res.answersLeft })));
    }
    sound.wrong();
    buzz(60);
    const left = res.attemptsLeft >= 0 ? tn('attempts_left', res.attemptsLeft) + '.' : t('try_again');
    const msg = res.outcome === 'wrong'
      ? [h('strong', {}, t('not_quite', { answer: res.display })), ' ', res.reason || '', ' ', left]
      : [h('strong', {}, t('not_on_list', { input: res.display })), ' ', left];
    extra.replaceChildren(h('div', { class: 'notice bad shake' }, msg));
    const tries = app.querySelector('.tries');
    const fresh = attemptsLine(q);
    if (tries) tries.replaceWith(fresh); else extra.before(fresh);
    if (input) {
      input.value = '';
      input.classList.remove('shake');
      void input.offsetWidth;
      input.classList.add('shake');
      input.focus();
    }
  }

  // ------------------------------------------------------------ feedback

  function renderFeedback(q) {
    const d = state.day;
    const got = validFor(q.id);
    const next = d.finished
      ? h('button', { class: 'btn primary block', type: 'button', onclick: () => renderResults(true) }, t('see_results'))
      : h('button', { class: 'btn primary block', type: 'button', onclick: route }, t('next_question'));

    if (!got.length) {
      if (q.endReason === 'timeout') { sound.timeout(); buzz(120); } else sound.skip();
      render(h('div', { class: 'card stack' }, progressBar(),
        h('div', { class: 'result stack', '--tier': 'var(--bad)' },
          h('div', {}, h('span', { class: 'chip big-chip miss pop' }, endLabel(q.endReason))),
          h('div', { class: 'points' }, '+0'),
          h('div', { class: 'corrected' }, t('see_all_later'))),
        next));
      next.focus({ preventScroll: true });
      return;
    }

    // Count the points up first, then reveal which tier they came from.
    const total = got.reduce((s, x) => s + x.points, 0);
    const best = got.reduce((a, b) => (b.points > a.points ? b : a));
    const bt = tier(best.tier);
    const points = h('div', { class: 'points counting' }, '+0');
    const reveals = [];
    const blocks = got.map((x) => {
      const xt = tier(x.tier);
      const chipEl = h('div', { class: 'later' }, h('span', { class: 'chip big-chip' }, xt ? `${xt.emoji || ''} ${xt.label} · ${x.points}` : x.tier));
      const noteEl = x.note ? h('div', { class: 'note later' }, x.note) : null;
      reveals.push(chipEl, noteEl);
      return h('div', { class: 'stack', '--tier': tierVar(x.tier) },
        h('div', { class: 'answer' }, x.display),
        x.corrected && h('div', { class: 'corrected' }, t('you_typed', { input: x.input })),
        chipEl,
        noteEl);
    });
    const tries = q.attempts > got.length ? h('div', { class: 'muted small later' }, tn('after_tries', q.attempts)) : null;
    reveals.push(tries);
    const result = h('div', { class: `result stack${bt && bt.elite ? ' elite' : ''}`, '--tier': tierVar(best.tier) },
      blocks, points, tries);
    render(h('div', { class: 'card stack' }, progressBar(), result, next));
    next.focus({ preventScroll: true });

    countUp(points, total, {
      prefix: '+',
      duration: 500 + Math.min(total, 100) * 6,
      done: () => {
        points.classList.remove('counting');
        points.classList.add('landed');
        reveals.filter(Boolean).forEach((el, i) => setTimeout(() => el.classList.add('shown'), i * 90));
        if (bt && bt.elite) {
          sound.elite();
          burst(result, bt.emoji || '✨');
          buzz([40, 40, 80]);
        } else {
          sound.correct(tierRank(best.tier));
        }
      },
    });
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
    sound.click();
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

  // renderResults shows the day's score. celebrate: count it up with sound
  // (straight after the last question), rather than on a later visit.
  async function renderResults(celebrate) {
    stopTimer();
    const d = state.day;
    saveScore();
    const rows = h('ul', { class: 'rows' }, d.questions.map((q, i) => {
      const got = validFor(q.id);
      const wrong = q.attempts - got.length;
      return h('li', { '--i': i },
        h('div', { class: 'q' }, q.prompt),
        got.length
          ? got.map((x) => h('div', { class: 'a' }, h('span', {}, x.display), chip(x)))
          : h('div', { class: 'a' }, h('span', { class: 'muted' }, '-'), chip({ outcome: q.endReason })),
        wrong > 0 && h('div', { class: 'muted small' }, tn('wrong_first', wrong)));
    }));
    const num = h('div', { class: 'num' }, celebrate ? '0' : String(d.score));
    const line = h('div', { class: 'emoji-line', 'aria-hidden': 'true' },
      [...emojiLines().join(' ')].map((ch, i) => h('span', { '--i': i, class: celebrate ? 'later' : '' }, ch)));
    render(
      h('div', { class: 'card stack' },
        h('div', { class: 'eyebrow', style: { textAlign: 'center' } }, `${g().name} #${d.number} · ${prettyDate(d.date)}`),
        h('div', { class: 'score' }, num, h('div', { class: 'muted' }, t('out_of', { n: d.maxScore }))),
        line,
        d.provisional && h('div', { class: 'notice small' }, t('provisional')),
        d.settled && h('div', { class: 'notice small' }, t('settled')),
        h('div', { class: 'btn-row' },
          h('button', { class: 'btn primary', type: 'button', onclick: share }, t('share')),
          h('button', { class: 'btn', type: 'button', onclick: () => { sound.click(); renderReveal(); } }, t('see_all')))),
      h('div', { class: 'card' }, rows),
      h('div', { class: 'card' }, stats()));
    if (celebrate) {
      countUp(num, d.score, {
        duration: 900,
        done: () => {
          num.classList.add('landed');
          sound.finish();
          line.querySelectorAll('.later').forEach((el, i) => setTimeout(() => el.classList.add('shown'), i * 70));
        },
      });
    }
    const arch = await archive();
    if (arch) {
      arch.classList.add('enter');
      app.append(arch);
    }
  }

  // -------------------------------------------------------------- reveal

  async function renderReveal() {
    const d = state.day;
    const r = await api(`api/reveal?date=${d.date}`);
    if (!r.ok) return toast(t('reveal_error'));
    const back = h('button', { class: 'btn block', type: 'button', onclick: () => { sound.click(); renderResults(false); } }, t('back_to_results'));
    const cards = r.data.questions.map((q) => h('div', { class: 'card stack' },
      h('h2', { class: 'prompt', style: { fontSize: '1.15rem' } }, q.prompt),
      h('div', { class: 'muted small' }, q.players
        ? tn('players_answered', q.players) + (d.playerData ? ` · ${t('tiers_adjust')}` : '')
        : t('no_players')),
      h('ul', { class: 'reveal-list' }, q.answers.map((a, i) => {
        const at = tier(a.tier);
        return h('li', { class: a.yours ? 'yours' : '', '--i': Math.min(i, 20) },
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
    sound.click();
    if (dlg.showModal) dlg.showModal(); else dlg.setAttribute('open', '');
  });
  setupMute();

  load();
})();
