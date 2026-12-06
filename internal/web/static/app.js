'use strict';
{
const $ = id => document.getElementById(id);
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const fmt = ms => { if (ms == null) return '–'; const m = Math.floor(ms / 60000), s = (ms % 60000) / 1000; return m ? `${m}:${s.toFixed(3).padStart(6, '0')}` : s.toFixed(3); };
const last = n => n.split(' ').slice(1).join(' ') || n;
const toMs = t => { const [m, s] = String(t).split(':'); return s == null ? Math.round(+m * 1000) : +m * 60000 + Math.round(+s * 1000); };
const CLASSES = ['MotoGP', 'Moto2', 'Moto3', 'MotoE'];
const SLOTS = ['--s1', '--s2', '--s3', '--s4', '--s5', '--s6'];
const STATUS = { OUTSTND: 'DNF', NOTFINISHFIRST: 'DNF', NOTSTARTED: 'DNS', NOTCLASSIFIED: 'NC', DISQUALIFIED: 'DSQ' };

async function api(path, opts) {
  const r = await fetch('api/' + path, opts);
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(body.error || `HTTP ${r.status}`);
  return body;
}
const store = {
  get(k) { try { return localStorage.getItem(k); } catch (e) { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch (e) {} },
};

/* ---------- theme ---------- */
function applyTheme(t) {
  if (t === 'light' || t === 'dark') document.documentElement.dataset.theme = t;
  else delete document.documentElement.dataset.theme;
  $('theme').querySelectorAll('button').forEach(b => b.setAttribute('aria-pressed', b.dataset.themeSet === (t || 'auto')));
  redrawCharts();
}
$('theme').onclick = e => { const t = e.target.dataset?.themeSet; if (!t) return; store.set('theme', t); applyTheme(t); };

/* ---------- routing ---------- */
// #/explore/2026/VAL/MotoGP/RAC   #/sync/2026
function route() {
  const [view, ...rest] = location.hash.replace(/^#\/?/, '').split('/').map(decodeURIComponent);
  const v = view === 'sync' ? 'sync' : 'explore';
  $('view-explore').hidden = v !== 'explore';
  $('view-sync').hidden = v !== 'sync';
  document.querySelectorAll('.nav a').forEach(a => { if (a.dataset.view === v) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current'); });
  if (v === 'sync') Sync.show(+rest[0] || null); else { Sync.stopIdle(); Explore.show(rest); }
}
function setHash(h) { if (location.hash !== h) history.replaceState(null, '', h); }
window.addEventListener('hashchange', route);

/* ---------- explore ---------- */
let redrawCharts = () => {};
const Explore = (() => {
  let lib = null, D = null, cur = null;
  const sel = new Map();
  const col = n => sel.has(n) ? `var(${SLOTS[sel.get(n)]})` : null;
  const isRace = k => /^(RAC|SPR)/.test(k);

  async function loadLibrary(force) {
    if (!lib || force) lib = await api('library');
    return lib;
  }

  async function show([year, code, cls, key] = []) {
    try { await loadLibrary(); } catch (e) { $('title').textContent = 'Could not load: ' + e.message; return; }
    $('empty').hidden = lib.length > 0;
    $('explore-body').hidden = lib.length === 0;
    if (!lib.length) return;
    const events = [];
    lib.forEach(e => { if (!events.some(x => x.year === e.year && x.code === e.code)) events.push(e); });
    const years = [...new Set(events.map(e => e.year))];
    $('ev').innerHTML = years.map(y => `<optgroup label="${y}">` + events.filter(e => e.year === y).map(e => `<option value="${e.year}/${esc(e.code)}">${esc(e.name)} (${esc(e.code)})</option>`).join('') + '</optgroup>').join('');
    const sameEvent = e => e.year === +year && e.code === code;
    const entry = lib.find(e => sameEvent(e) && e.class === cls)
      || lib.find(e => sameEvent(e) && e.class === 'MotoGP')
      || lib.find(sameEvent)
      || lib.find(e => e.year === lib[0].year && e.code === lib[0].code && e.class === 'MotoGP')
      || lib[0];
    await open(entry.year, entry.code, entry.class, key);
  }

  async function open(year, code, cls, key) {
    if (!(D && D.year === year && D.code === code && D.class === cls)) {
      $('finding').textContent = 'Loading…';
      try { D = await api(`events/${year}/${encodeURIComponent(code)}/${encodeURIComponent(cls)}`); }
      catch (e) { $('finding').textContent = 'Could not load this event: ' + e.message; return; }
    }
    $('ev').value = `${year}/${code}`;
    $('title').textContent = `${D.name} ${D.year}`;
    $('sub').textContent = [D.circuit, D.place, D.country, D.date].filter(Boolean).join(' · ');
    $('classes').innerHTML = D.classes.map(c => `<button data-c="${esc(c)}" aria-pressed="${c === D.class}">${esc(c)}</button>`).join('');
    $('tabs').innerHTML = D.order.map(k => `<button data-k="${esc(k)}">${esc(D.sessions[k].label)}</button>`).join('');
    const def = D.order.slice().reverse().find(isRace) || D.order.at(-1);
    const k = D.sessions[key] ? key : def;
    if (!sel.size) D.sessions[def].riders.filter(r => r.pos).slice(0, 4).forEach((r, i) => sel.set(r.n, i));
    showSession(k);
  }

  $('ev').onchange = () => {
    const [y, c] = $('ev').value.split('/');
    const entry = lib.find(e => e.year === +y && e.code === c && e.class === D?.class) || lib.find(e => e.year === +y && e.code === c);
    open(entry.year, entry.code, entry.class);
  };
  $('classes').onclick = e => { const c = e.target.dataset?.c; if (c) open(D.year, D.code, c, cur?.key); };
  $('tabs').onclick = e => { const k = e.target.dataset?.k; if (k) showSession(k); };

  function model(key) {
    const S = D.sessions[key], byN = new Map();
    S.riders.forEach(r => byN.set(r.n, { ...r, laps: [] }));
    S.laps.forEach(([n, lap, ms, t1, t2, t3, t4, spd, canc, pit, run, front, rear]) => {
      if (!byN.has(n)) byN.set(n, { n, name: `#${n}`, laps: [] });
      byN.get(n).laps.push({ lap, ms, t: [t1, t2, t3, t4], spd, canc, pit, run, front, rear });
    });
    for (const r of byN.values()) {
      // Only the first run of a race starts from the grid.
      const first = new Map();
      r.laps.forEach(l => { if (!(first.get(l.run) <= l.lap)) first.set(l.run, l.lap); });
      r.laps.forEach(l => { l.out = (!isRace(key) || l.run > 1) && first.get(l.run) === l.lap; });
      const ok = r.laps.filter(l => !l.canc && !l.pit && !l.out);
      r.best = ok.length ? Math.min(...ok.map(l => l.ms)) : null;
      r.clean = ok.filter(l => r.best && l.ms <= r.best * 1.07);
      r.bs = [0, 1, 2, 3].map(i => { const v = ok.map(l => l.t[i]).filter(Boolean); return v.length ? Math.min(...v) : null; });
      r.ideal = r.bs.every(Boolean) ? r.bs.reduce((a, b) => a + b, 0) : null;
      r.top = Math.max(0, ...r.laps.map(l => l.spd || 0)) || null;
      const c = r.clean.map(l => l.ms).sort((a, b) => a - b);
      r.med = c.length ? c[Math.floor(c.length / 2)] : null;
      r.sd = c.length > 2 ? Math.sqrt(c.reduce((a, b) => a + (b - r.med) ** 2, 0) / c.length) : null;
      const runs = [...new Set(r.laps.map(l => l.run))];
      const pairs = [...new Set(r.laps.filter(l => l.front).map(l => `${l.front}/${l.rear}`.replace(/Slick-/g, '').replace(/Wet-/g, 'Wet ')))];
      r.tyres = r.laps.length ? `${runs.length} run${runs.length > 1 ? 's' : ''}${pairs.length ? ', ' + pairs.join(', ') : ''}` : '–';
    }
    const riders = [...byN.values()].sort((a, b) => (a.pos ?? 999) - (b.pos ?? 999) || (a.best ?? 1e9) - (b.best ?? 1e9));
    return { key, label: S.label, race: isRace(key), riders, S };
  }

  function showSession(key) {
    cur = model(key);
    setHash(`#/explore/${D.year}/${encodeURIComponent(D.code)}/${encodeURIComponent(D.class)}/${encodeURIComponent(key)}`);
    render();
  }

  function kpis(a) { $('kpis').innerHTML = a.map(([v, l]) => `<div class="kpi"><b>${esc(v)}</b><span>${esc(l)}</span></div>`).join(''); }

  function render() {
    const M = cur, R = M.riders, S = M.S, c = S.condition || {};
    $('tabs').querySelectorAll('button').forEach(b => b.setAttribute('aria-pressed', b.dataset.k === M.key));
    $('cond').textContent = [c.track && `${c.track} track`, c.weather, c.air && `air ${c.air}`, c.ground && `ground ${c.ground}`, c.humidity && `humidity ${c.humidity}`].filter(Boolean).join(' · ');
    $('warn').hidden = !S.mismatches?.length;
    $('warn').textContent = S.mismatches?.length ? `Check: parsed lap counts differ from the official classification for ${S.mismatches.join(', ')}.` : '';
    const by = (f, dir = 1) => R.filter(r => f(r) != null).sort((a, b) => dir * (f(a) - f(b)));
    const fast = by(r => r.best), fl = fast[0], ts = by(r => r.top, -1)[0], ib = by(r => r.ideal)[0];
    const K = [];
    if (!fl) { $('finding').textContent = S.laps.length ? `No full timed laps in ${M.label}.` : `No lap data for ${M.label} yet. The official timing PDF may not be published; sync again later.`; kpis([]); }
    else if (M.race) {
      const fin = R.filter(r => r.time && r.pos), p1 = fin[0], p2 = fin[1];
      const delta = p1 && p2 ? toMs(p2.time) - toMs(p1.time) : NaN;
      const gap = Number.isFinite(delta) ? delta : null;
      $('finding').textContent = (p1 ? `${p1.name} won the ${M.label.toLowerCase()}` + (gap != null ? ` by ${(gap / 1000).toFixed(3)}s from ${p2.name}. ` : '. ') : '') + `${fl.name} set the fastest lap, ${fmt(fl.best)}.`;
      if (gap != null) K.push([`+${(gap / 1000).toFixed(3)}s`, 'Winning margin']);
      K.push([fmt(fl.best), `Fastest lap, ${last(fl.name)}`]);
      if (ts) K.push([`${ts.top.toFixed(1)} km/h`, `Top speed, ${last(ts.name)}`]);
      K.push([`${fin.length} of ${R.length}`, 'Classified finishers']);
      kpis(K);
    } else {
      const p2 = fast[1];
      $('finding').textContent = `${fl.name} topped ${M.label} with ${fmt(fl.best)}` + (p2 ? `, ${((p2.best - fl.best) / 1000).toFixed(3)}s clear of ${p2.name}.` : '.') + (ib ? ` With best sectors added together, ${ib.name} had a ${fmt(ib.ideal)} lap in hand.` : '');
      K.push([fmt(fl.best), `Fastest lap, ${last(fl.name)}`]);
      if (fast.length > 1) K.push([`${((fast.at(-1).best - fl.best) / 1000).toFixed(3)}s`, 'Spread, first to last']);
      if (ib) K.push([fmt(ib.ideal), `Best ideal lap, ${last(ib.name)}`]);
      if (ts) K.push([`${ts.top.toFixed(1)} km/h`, `Top speed, ${last(ts.name)}`]);
      kpis(K);
    }
    const legend = R.filter(r => sel.has(r.n)).map(r => `<span><i style="background:${col(r.n)}"></i>${esc(last(r.name))}</span>`).join('') || '<span class="hint">Click riders in the timing sheet to compare them.</span>';
    $('legend').innerHTML = legend; $('legend2').innerHTML = legend;
    if (M.race) {
      $('mainH').textContent = 'Gap to the leader, lap by lap';
      $('mainN').textContent = 'Seconds behind whoever led at the end of each lap. Grey lines are the rest of the field.';
      $('main').innerHTML = '<div class="fig" id="gapfig"></div>';
      lineChart($('gapfig'), gapSeries(M), { invert: true, yfmt: v => v === 0 ? 'Leader' : `+${v.toFixed(0)}s`, tfmt: v => v === 0 ? 'leader' : `+${v.toFixed(3)}s`, cap: 30 });
    } else {
      $('mainH').textContent = 'Best lap versus ideal lap';
      $('mainN').textContent = 'Filled dot: best lap. Hollow ring: best sectors added together. A long bar means time left on the table.';
      dumbbell(M);
    }
    lineChart($('trace'), R.map(r => ({ n: r.n, name: r.name, pts: r.clean.map(l => [l.lap, l.ms / 1000]) })), { yfmt: v => fmt(Math.round(v * 1000)).replace(/\.\d+$/, m => m.slice(0, 2)), tfmt: v => fmt(Math.round(v * 1000)), gapBreak: true });
    table(M);
  }

  function gapSeries(M) {
    const cum = new Map(), lead = [];
    M.riders.forEach(r => { let c = 0; const a = r.laps.slice().sort((x, y) => x.lap - y.lap).map(l => c += l.ms); cum.set(r.n, a); a.forEach((v, i) => lead[i] = Math.min(lead[i] ?? Infinity, v)); });
    return M.riders.map(r => ({ n: r.n, name: r.name, pts: cum.get(r.n).map((v, i) => [i + 1, (v - lead[i]) / 1000]) }));
  }

  function lineChart(el, series, o) {
    const draw = () => {
      const W = el.clientWidth, H = el.clientHeight, nar = W < 520, m = { l: nar ? 44 : 56, r: nar ? 72 : 104, t: 12, b: 30 };
      const hi = series.filter(s => sel.has(s.n)), all = series.flatMap(s => s.pts);
      if (!all.length || !W) { el.innerHTML = ''; return; }
      const xs = all.map(p => p[0]), x0 = Math.min(...xs), x1 = Math.max(...xs);
      const ys = (hi.length ? hi : series).flatMap(s => s.pts.map(p => p[1]));
      let y0 = Math.min(...all.map(p => p[1])), y1 = ys.length ? Math.max(...ys) : y0 + 1;
      if (o.cap) y1 = Math.min(Math.max(y1, 5), o.cap);
      if (!o.invert) { const sorted = all.map(p => p[1]).sort((a, b) => a - b); y1 = Math.max(y1, sorted[Math.floor(sorted.length * .9)]); y0 = Math.floor(y0 * 2) / 2; }
      if (y1 <= y0) y1 = y0 + 1;
      const X = v => m.l + (v - x0) / ((x1 - x0) || 1) * (W - m.l - m.r);
      const Y = v => o.invert ? m.t + (v - y0) / (y1 - y0) * (H - m.t - m.b) : H - m.b - (v - y0) / (y1 - y0) * (H - m.t - m.b);
      const step = [.5, 1, 2, 5, 10, 15, 20, 30].find(s => (y1 - y0) / s <= 6) || 60;
      let g = '';
      for (let v = Math.ceil(y0 / step) * step; v <= y1 + 1e-9; v += step) g += `<line x1="${m.l}" x2="${W - m.r}" y1="${Y(v)}" y2="${Y(v)}" stroke="var(--rule)"/><text x="${m.l - 6}" y="${Y(v) + 4}" text-anchor="end">${esc(o.yfmt(v))}</text>`;
      const xstep = Math.max(1, Math.ceil((x1 - x0) / (nar ? 5 : 10)));
      for (let v = x0; v <= x1; v += xstep) g += `<text x="${X(v)}" y="${H - 8}" text-anchor="middle">${v === x0 ? 'Lap ' : ''}${v}</text>`;
      const path = s => { let d = '', prev = null; for (const [x, y] of s.pts) { const yy = Y(Math.min(y, y1 + (o.invert ? (y1 - y0) * .04 : 0))); d += (prev !== null && (!o.gapBreak || x === prev + 1) ? 'L' : 'M') + X(x).toFixed(1) + ',' + yy.toFixed(1); prev = x; } return d; };
      const cid = 'c' + el.id;
      g += `<clipPath id="${cid}"><rect x="${m.l}" y="${m.t - 4}" width="${W - m.l - m.r + 4}" height="${H - m.t - m.b + 8}"/></clipPath>`;
      g += `<g clip-path="url(#${cid})">` + series.filter(s => !sel.has(s.n)).map(s => `<path d="${path(s)}" fill="none" stroke="var(--faint)" stroke-width="1.2"/>`).join('')
        + hi.map(s => `<path d="${path(s)}" fill="none" stroke="${col(s.n)}" stroke-width="2.2" stroke-linejoin="round"/>`).join('') + '</g>';
      const ends = hi.filter(s => s.pts.length).map(s => { const p = s.pts.at(-1); return { s, x: X(p[0]), y: Y(Math.min(p[1], y1)), cy: Y(Math.min(p[1], y1)) }; }).sort((a, b) => a.y - b.y);
      ends.forEach((e, i) => { if (i && e.y - ends[i - 1].y < 15) e.y = ends[i - 1].y + 15; });
      g += ends.map(e => `<circle cx="${e.x}" cy="${e.cy}" r="3.5" fill="${col(e.s.n)}"/><text class="lbl" x="${e.x + 8}" y="${e.y + 4}">${esc(last(e.s.name))}</text>`).join('');
      g += `<line class="xh" y1="${m.t}" y2="${H - m.b}" stroke="var(--mute)" stroke-dasharray="3 3" visibility="hidden"/><rect x="${m.l}" y="0" width="${W - m.l - m.r}" height="${H}" fill="transparent" class="hit"/>`;
      el.innerHTML = `<svg>${g}</svg><div class="tip" hidden></div>`;
      const hit = el.querySelector('.hit'), tip = el.querySelector('.tip'), xh = el.querySelector('.xh');
      hit.onpointermove = e => {
        const bx = el.getBoundingClientRect(), px = e.clientX - bx.left, lap = Math.round(x0 + (px - m.l) / (W - m.l - m.r) * (x1 - x0));
        const rows = (hi.length ? hi : series.slice(0, 5)).map(s => [s, s.pts.find(p => p[0] === lap)]).filter(r => r[1]).sort((a, b) => a[1][1] - b[1][1]);
        if (!rows.length) { tip.hidden = true; xh.setAttribute('visibility', 'hidden'); return; }
        xh.setAttribute('x1', X(lap)); xh.setAttribute('x2', X(lap)); xh.setAttribute('visibility', 'visible');
        tip.innerHTML = `<b>Lap ${lap}</b><br>` + rows.map(([s, p]) => `<i style="background:${col(s.n) || 'var(--faint)'}"></i>${esc(last(s.name))} ${esc(o.tfmt(p[1]))}`).join('<br>');
        tip.hidden = false; const tx = X(lap) + 12, tw = tip.offsetWidth; tip.style.left = (tx + tw > W ? X(lap) - tw - 12 : tx) + 'px'; tip.style.top = m.t + 'px';
      };
      hit.onpointerleave = () => { tip.hidden = true; xh.setAttribute('visibility', 'hidden'); };
    };
    el._draw = draw;
    el._ro?.disconnect(); el._ro = new ResizeObserver(draw); el._ro.observe(el);
  }
  redrawCharts = () => { ['gapfig', 'trace'].forEach(id => $(id)?._draw?.()); };

  function dumbbell(M) {
    const R = M.riders.filter(r => r.best).sort((a, b) => a.best - b.best);
    if (!R.length) { $('main').innerHTML = ''; return; }
    const lo = Math.min(...R.map(r => r.ideal ?? r.best)), hi = Math.max(lo + 500, Math.min(Math.max(...R.map(r => r.best)), lo + 4000));
    const P = v => Math.min(100, (v - lo) / (hi - lo) * 96 + 2);
    $('main').innerHTML = '<div class="db">' + R.map(r => {
      const c = col(r.n) || 'var(--mute)', b = P(r.best), i = P(r.ideal ?? r.best);
      return `<div class="dbrow" data-n="${r.n}" title="Best ${fmt(r.best)} · ideal ${fmt(r.ideal)}"><span>${esc(last(r.name))}</span><div class="track"><div class="bar" style="left:${i}%;width:${b - i}%"></div><div class="dot ideal" style="left:${i}%;border-color:${c}"></div><div class="dot" style="left:${b}%;background:${c}"></div></div><span class="v">+${((r.best - (r.ideal ?? r.best)) / 1000).toFixed(3)}</span></div>`;
    }).join('') + '</div>';
    $('main').querySelectorAll('.dbrow').forEach(e => e.onclick = () => toggle(+e.dataset.n));
  }

  function table(M) {
    const R = M.riders, mins = k => Math.min(...R.map(k).filter(v => v != null));
    const bBest = mins(r => r.best), bIdeal = mins(r => r.ideal), bS = [0, 1, 2, 3].map(i => mins(r => r.bs[i])), bTop = Math.max(...R.map(r => r.top || 0)), bMed = mins(r => r.med);
    const c = (v, b, f) => `<td${v != null && v === b ? ' class="sb"' : ''}>${v == null ? '–' : f(v)}</td>`;
    $('tbl').innerHTML = `<thead><tr><th>Pos</th><th>Rider</th><th>Laps</th><th>Best lap</th><th>Ideal lap</th><th>T1</th><th>T2</th><th>T3</th><th>T4</th><th>Top km/h</th><th>Median pace</th><th>Spread (σ)</th><th style="text-align:left">Tyres F / R</th></tr></thead><tbody>` +
      R.map(r => `<tr data-n="${r.n}"><td>${esc(r.pos ?? STATUS[r.status] ?? r.status ?? '–')}</td><td><span class="sw" style="${sel.has(r.n) ? `background:${col(r.n)};border-color:${col(r.n)}` : ''}"></span>${esc(r.name)} <span class="hint">${esc(r.make)}</span></td><td>${r.laps.length}</td>` +
        c(r.best, bBest, fmt) + c(r.ideal, bIdeal, fmt) + r.bs.map((v, i) => c(v, bS[i], v => (v / 1000).toFixed(3))).join('') + c(r.top, bTop, v => v.toFixed(1)) + c(r.med, bMed, fmt) +
        `<td>${r.sd == null ? '–' : (r.sd / 1000).toFixed(3) + 's'}</td><td style="text-align:left">${esc(r.tyres)}</td></tr>`).join('') + '</tbody>';
    $('tbl').querySelectorAll('tbody tr').forEach(e => e.onclick = () => toggle(+e.dataset.n));
  }

  function toggle(n) {
    if (sel.has(n)) sel.delete(n);
    else { const used = new Set(sel.values()), free = SLOTS.findIndex((_, i) => !used.has(i)); if (free < 0) return; sel.set(n, free); }
    render();
  }

  return { show, refresh: () => { lib = null; D = null; } };
})();

/* ---------- sync ---------- */
const Sync = (() => {
  let years = null, year = null, catalog = null, polling = null, lastJobState = '';
  const picked = new Set();
  const classesKey = 'syncClasses';
  const chosenClasses = () => [...$('sy-classes').querySelectorAll('input:checked')].map(i => i.value);

  $('sy-classes').innerHTML = CLASSES.map(c => `<label class="check"><input type="checkbox" value="${c}"> ${c}</label>`).join('');
  const saved = (store.get(classesKey) || 'MotoGP').split(',');
  $('sy-classes').querySelectorAll('input').forEach(i => { i.checked = saved.includes(i.value); });
  $('sy-classes').onchange = () => { store.set(classesKey, chosenClasses().join(',')); renderTable(); };
  $('sy-year').onchange = () => { setHash(`#/sync/${$('sy-year').value}`); loadCatalog(+$('sy-year').value); };
  $('sy-selected').onclick = () => submit([...picked]);
  $('sy-all').onclick = () => submit([]);

  async function show(y) {
    $('sy-error').hidden = true;
    try { years ??= await api('seasons'); }
    catch (e) { showError('Could not reach the MotoGP API: ' + e.message); years = null; return; }
    const thisYear = new Date().getFullYear();
    year = y && years.includes(y) ? y : (years.includes(thisYear) ? thisYear : years[0]);
    $('sy-year').innerHTML = years.map(v => `<option value="${v}">${v}</option>`).join('');
    $('sy-year').value = year;
    await loadCatalog(year);
    poll();
  }

  function showError(msg) { $('sy-error').textContent = msg; $('sy-error').hidden = false; }

  async function loadCatalog(y) {
    if (y !== catalog?.year) {
      picked.clear();
      catalog = null;
      $('sy-table').replaceChildren();
      updateButtons();
    }
    year = y;
    try {
      const loaded = await api(`catalog/${y}`);
      if (y !== year) return;
      catalog = loaded;
      $('sy-error').hidden = true;
    } catch (e) {
      if (y === year) showError('Could not load the event list: ' + e.message);
      return;
    }
    renderTable();
  }

  function cell(ev, c) {
    const st = ev.local?.[c];
    if (st) {
      const part = st.with_laps < st.sessions, link = `#/explore/${year}/${encodeURIComponent(ev.code)}/${encodeURIComponent(c)}`;
      return `<span class="st ${part || st.mismatches ? 'part' : 'ok'}"><a href="${link}">${st.sessions} sessions${part ? `, ${st.sessions - st.with_laps} without laps` : ''}${st.mismatches ? ', check' : ''}</a></span>`;
    }
    if (ev.finished) return '<span class="st">Not synced</span>';
    if (ev.started) return '<span class="st">In progress</span>';
    return '<span class="st">Upcoming</span>';
  }

  function renderTable() {
    if (!catalog) return;
    const cls = chosenClasses();
    const dates = e => { const a = new Date(e.start + 'T12:00:00Z'), b = new Date(e.end + 'T12:00:00Z'); const o = { month: 'short', day: 'numeric', timeZone: 'UTC' }; return `${a.toLocaleDateString(undefined, o)} – ${b.toLocaleDateString(undefined, { day: 'numeric', timeZone: 'UTC' })}`; };
    const rows = catalog.events.map(e => {
      const can = e.started;
      if (!can) picked.delete(e.code);
      return `<tr class="${can ? '' : 'off'}"><td><input type="checkbox" data-code="${esc(e.code)}" ${can ? '' : 'disabled'} ${picked.has(e.code) ? 'checked' : ''} aria-label="Select ${esc(e.name)}"></td><td>${esc(dates(e))}</td><td><b>${esc(e.name)}</b> <span class="hint">${esc(e.code)} · ${esc(e.circuit)}</span></td>${cls.map(c => `<td>${cell(e, c)}</td>`).join('')}</tr>`;
    }).join('');
    $('sy-table').innerHTML = `<thead><tr><th><input type="checkbox" id="sy-pick-all" aria-label="Select all started events"></th><th>Dates</th><th>Event</th>${cls.map(c => `<th>${c}</th>`).join('')}</tr></thead><tbody>${rows || '<tr><td colspan="9">No events in this season.</td></tr>'}</tbody>`;
    $('sy-table').querySelectorAll('tbody input').forEach(i => i.onchange = () => { i.checked ? picked.add(i.dataset.code) : picked.delete(i.dataset.code); updateButtons(); });
    $('sy-pick-all').onchange = e => { $('sy-table').querySelectorAll('tbody input:not(:disabled)').forEach(i => { i.checked = e.target.checked; i.checked ? picked.add(i.dataset.code) : picked.delete(i.dataset.code); }); updateButtons(); };
    updateButtons();
  }

  function updateButtons() {
    const n = picked.size, cls = chosenClasses().length;
    $('sy-selected').disabled = !catalog || !n || !cls;
    $('sy-selected').textContent = n ? `Sync ${n} selected` : 'Sync selected';
    $('sy-all').disabled = !catalog || !cls || !catalog.events.some(e => e.finished);
  }

  async function submit(events) {
    try {
      await api('sync', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ year, classes: chosenClasses(), events, force: $('sy-force').checked }) });
      picked.clear(); renderTable(); poll();
    } catch (e) { showError('Could not start the sync: ' + e.message); }
  }

  function renderJob(j) {
    const pct = j.total ? Math.round(j.done / j.total * 100) : 0;
    const what = `${j.request.year} · ${j.request.classes.join(', ')} · ${j.request.events?.length ? j.request.events.join(', ') : 'all finished events'}`;
    const active = j.state === 'running' || j.state === 'queued';
    return `<h3>${active ? (j.state === 'queued' ? 'Waiting to start' : 'Syncing') : j.state === 'done' ? 'Sync finished' : j.state === 'cancelled' ? 'Sync cancelled' : 'Sync failed'} <span>${esc(what)}</span>${active ? `<button class="btn" data-cancel="${esc(j.id)}" style="margin-left:auto">Cancel</button>` : ''}</h3>
      <div class="meter" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${pct}"><i style="width:${pct}%"></i></div>
      <div class="hint">${j.total ? `${j.done} of ${j.total} sessions · ${j.synced} downloaded · ${j.skipped} already stored${j.errors ? ` · ${j.errors} errors` : ''}` : esc(j.current || 'Planning…')}${j.current && j.total ? ` · now: ${esc(j.current)}` : ''}</div>
      ${j.error ? `<p class="warn" style="margin-top:8px">${esc(j.error)}</p>` : ''}
      <pre class="joblog">${esc(j.log?.slice(-40).join('\n'))}</pre>`;
  }

  async function poll() {
    clearTimeout(polling);
    let jobs;
    try { jobs = (await api('sync')).jobs; } catch (e) { polling = setTimeout(poll, 5000); return; }
    const active = jobs.find(j => j.state === 'running' || j.state === 'queued');
    const shown = active || jobs[0];
    $('job').hidden = !shown;
    if (shown) { $('job').innerHTML = renderJob(shown); $('job').querySelector('[data-cancel]')?.addEventListener('click', e => api(`sync/${e.target.dataset.cancel}/cancel`, { method: 'POST' }).then(poll)); }
    $('jobs').innerHTML = jobs.map(j => `<div class="row"><b>${esc(j.state)}</b> · ${esc(new Date(j.created).toLocaleString())} · ${j.request.year} ${esc(j.request.classes.join(', '))} ${esc(j.request.events?.join(', ') || 'all')} · ${j.synced} downloaded, ${j.skipped} stored, ${j.errors} errors</div>`).join('') || '<p class="hint">No syncs since the server started.</p>';
    const state = shown ? `${shown.id}:${shown.state}:${shown.synced}` : '';
    if (state !== lastJobState) {
      lastJobState = state;
      Explore.refresh();
      if (year && !$('view-sync').hidden) loadCatalog(year);
    }
    if (active && !$('view-sync').hidden) polling = setTimeout(poll, 1000);
  }

  return { show, stopIdle: () => clearTimeout(polling) };
})();

applyTheme(store.get('theme') || 'auto');
api('health').then(h => { $('version').textContent = h.version && h.version !== 'dev' ? `Version ${h.version}.` : ''; }).catch(() => {});
route();
}
