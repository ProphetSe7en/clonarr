// Overview: a page of cards about the library of one app. Numbers along
// the top, cards below. The cards are the user's to pick, change, move and
// remove; the standard set is what a new user gets. The server
// (GET /api/overview/<instance>) lists every movie, or every series split
// into groups of alike episode files; all counting happens here. The
// Upgrade Search, Sync and Rename cards read what those pages read.

const SOURCE_LABELS = { remux: 'Remux', bluray: 'Bluray', web: 'WEB', tv: 'TV', dvd: 'DVD', other: 'Other' };
const SOURCE_RANK = ['Remux', 'Bluray', 'WEB', 'TV', 'DVD', 'Other', ''];
const BAND_LABELS = ['Under the minimum score', 'Between minimum and cutoff', 'At the cutoff score'];
// Dolby Vision is kept with the layer under it, as the Arr reports it;
// the Arr does not tell the DV profile (7, 8.1) or FEL and MEL.
const isDv = h => h === 'dv' || (h || '').startsWith('dv-');
const hdrGroup = h => (isDv(h) ? 'dv' : h);
const HDR_LABELS = { dv: 'Dolby Vision', hdr10p: 'HDR10+', hdr10: 'HDR10', hdr: 'Other HDR', sdr: 'SDR' };
const HDR_ORDER = ['dv', 'hdr10p', 'hdr10', 'hdr', 'sdr'];
const DV_LABELS = { 'dv-hdr10': 'DV + HDR10', 'dv-hdr10p': 'DV + HDR10+', dv: 'DV, no fallback', 'dv-hlg': 'DV + HLG', 'dv-sdr': 'DV + SDR' };
// Audio the way the Arr names it. Lossless: the codecs that keep every bit
// of the disc's sound.
const AUDIO_LABELS = { 'DTS-X': 'DTS:X' };
const LOSSLESS = ['TrueHD', 'DTS-HD MA', 'DTS-X', 'FLAC', 'PCM', 'ALAC'];
const AUDIO_ORDER = ['TrueHD', 'DTS-X', 'DTS-HD MA', 'FLAC', 'PCM', 'ALAC', 'EAC3', 'DTS-HD HRA', 'DTS', 'AC3', 'AAC', 'HE-AAC', 'Opus', 'MP3'];

// One server row in the shape the page counts with.
function toItem(r, instId, idx) {
  const onDisk = r.n > 0;
  return {
    id: instId + ':' + r.item + ':' + idx,
    series: instId + ':' + r.item,
    key: r.key || (instId + ':' + r.item),
    inst: instId,
    title: r.title + (r.year ? ' (' + r.year + ')' : ''),
    tags: r.tags || [],
    prof: r.prof || 0,
    onDisk,
    episodes: r.n,
    sizeGb: (r.size || 0) / 1e9,
    res: onDisk ? (r.res || 0) : 0,
    source: onDisk ? (SOURCE_LABELS[r.source] || 'Other') : '',
    band: onDisk ? (r.band || 0) : -1,
    cut: r.cut || 0,
    mon: !!r.mon,
    avail: !!r.avail,
    miss: r.miss || 0,
    hdr: onDisk ? (r.hdr || '') : '',
    audio: onDisk ? (r.audio || '') : '',
    atmos: onDisk && !!r.atmos,
  };
}

// A movie in more than one Radarr instance counts once, as its best file:
// highest resolution, then the best source, score, HDR and audio. Tags of all copies and their
// total size are kept.
function fileScore(it) {
  if (!it.onDisk) return [-1];
  return [it.res, -SOURCE_RANK.indexOf(it.source), it.band, -HDR_ORDER.indexOf(hdrGroup(it.hdr) || 'sdr'),
    LOSSLESS.includes(it.audio) ? 1 : 0, it.atmos ? 1 : 0];
}
function beats(a, b) {
  const x = fileScore(a), y = fileScore(b);
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    if ((x[i] ?? -99) !== (y[i] ?? -99)) return (x[i] ?? -99) > (y[i] ?? -99);
  }
  return false;
}
function mergeByKey(items) {
  const by = new Map();
  for (const it of items) {
    const m = by.get(it.key);
    if (!m) { by.set(it.key, { ...it, tags: [...it.tags] }); continue; }
    const tags = [...m.tags];
    it.tags.forEach(t => { if (!tags.includes(t)) tags.push(t); });
    const size = m.sizeGb + it.sizeGb;
    const win = beats(it, m) ? { ...it } : m;
    win.mon = m.mon || it.mon; win.avail = m.avail || it.avail;
    win.tags = tags; win.sizeGb = size;
    by.set(it.key, win);
  }
  return [...by.values()];
}

let libMemo = { key: '', rows: [], raw: [] };
let tagMemo = { lib: null, tags: [] };
const statMemo = new Map();
const defaultShown = {};

// What a percentage card can count. Each property has a test on one item.
const PROPS = {
  uhd:      { label: '4K',                         color: '--app-color',            test: it => it.res === 2160 },
  hd:       { label: '1080p',                      color: '--accent-sky',           test: it => it.res === 1080 },
  dv:       { label: 'Dolby Vision',               color: '--accent-purple',        test: it => isDv(it.hdr) },
  hdr:      { label: 'HDR (any)',                  color: '--accent-orange-bright', test: it => !!it.hdr && it.hdr !== 'sdr' },
  atmos:    { label: 'Atmos',                      color: '--accent-sky',           test: it => it.atmos },
  lossless: { label: 'Lossless audio',             color: '--accent-teal',          test: it => LOSSLESS.includes(it.audio) },
  remux:    { label: 'Remux',                      color: '--accent-green',         test: it => it.source === 'Remux' },
  bluray:   { label: 'Bluray',                     color: '--accent-teal',          test: it => it.source === 'Bluray' },
  web:      { label: 'WEB',                        color: '--accent-orange-bright', test: it => it.source === 'WEB' },
  atcut:    { label: 'At the cutoff score',        color: '--accent-mint',          test: it => it.band === 2 },
  undermin: { label: 'Under the minimum score',    color: '--accent-pink',          test: it => it.band === 0 },
  wanted:   { label: 'Still upgraded by the Arr',  color: '--accent-purple',        test: it => it.cut > 0 },
};
const TAG_COLOR = '--accent-pink';
const BASES = {
  all:  { label: 'whole library', test: () => true },
  disk: { label: 'files on disk', test: it => it.onDisk },
  uhd:  { label: '4K only',       test: it => it.res === 2160 },
};
const COLORS = ['purple', 'teal', 'app', 'green', 'orange', 'pink', 'sky'];

// What a number card counts. Missing is what the Arr lists under Wanted,
// Missing: in Radarr every monitored movie with no file, out or not; in
// Sonarr the monitored episodes that have aired with no file.
const NUM_SETS = {
  radarr: [
    { key: 'all', label: 'All in Radarr', test: () => true },
    { key: 'file', label: 'With a file', test: it => it.onDisk },
    { key: 'missing', label: 'Missing', test: it => !it.onDisk && it.mon, noFile: true },
    { key: 'waiting', label: 'Not available yet', test: it => !it.onDisk && it.mon && !it.avail, noFile: true },
    { key: 'unmon', label: 'Not monitored', test: it => !it.mon },
  ],
  sonarr: [
    { key: 'all', label: 'All series', test: () => true },
    { key: 'file', label: 'Episodes with a file', test: it => it.onDisk },
    { key: 'missing', label: 'Missing episodes', test: it => it.miss > 0, noFile: true },
    { key: 'unmon', label: 'Series not monitored', test: it => !it.mon },
  ],
};

// Cards that sit in the row along the top.
const HERO_KINDS = ['num'];
// Cards that take a whole row in the grid.
const WIDE_KINDS = ['bars', 'profiles'];
// Cards with settings to change.
const EDIT_KINDS = ['', 'pct', 'num', 'bars', 'profiles'];

const BAR_KEYS = [
  { key: 'resolution', label: 'Resolution' }, { key: 'source', label: 'Source' },
  { key: 'hdr', label: 'Video (HDR)' }, { key: 'audio', label: 'Audio' }, { key: 'score', label: 'Score' },
];

// Ready-made cards. Those marked def make up the page a new user gets;
// every one can be added again from Add card after removing it.
const PRESETS = [
  { id: 'n-all', def: true, kind: 'num', set: 'all', show: 'count', color: 'app',
    r: ['Movies in Radarr', 'Every movie Radarr knows, with a file or not.'],
    s: ['Series in Sonarr', 'Every series Sonarr knows.'] },
  { id: 'n-file', def: true, kind: 'num', set: 'file', show: 'count', color: 'app',
    r: ['On disk', 'Movies that have a file.'],
    s: ['Episodes on disk', 'Episodes that have a file.'] },
  { id: 'n-size', def: true, kind: 'num', set: 'all', show: 'size', color: 'app',
    r: ['Size on disk', 'How much space the files take.'] },
  { id: 'n-missing', def: true, kind: 'num', set: 'missing', show: 'count', color: 'orange',
    r: ['Missing', 'Monitored movies with no file, out or not. The same count as Wanted, Missing in Radarr.'],
    s: ['Missing episodes', 'Monitored episodes that have aired but have no file. The same count as Wanted, Missing in Sonarr.'] },
  { id: 'upgrade', def: true, kind: 'upgrade', color: 'green',
    r: ['Upgrade Search', 'How far this turn has come, the next run, and what the last run grabbed. Live while a search is going.'] },
  { id: 'sync', def: true, kind: 'sync', color: 'sky',
    r: ['Profile sync', 'How many of the profiles clonarr keeps in sync are up to date, and any that failed.'] },
  { id: 'p-1080', def: 'sonarr', kind: 'pct', name: '1080p', props: ['hd'], base: 'disk', color: 'sky', detail: 'source',
    r: ['1080p', 'Share of the files that are 1080p, split by source.'] },
  { id: 'p-4k', def: true, kind: 'pct', name: '4K', props: ['uhd'], base: 'disk', color: 'app', detail: 'source',
    r: ['4K', 'Share of the files that are 4K, split by source.'] },
  { id: 'p-dv', def: true, kind: 'pct', name: 'Dolby Vision', props: ['dv'], base: 'uhd', color: 'purple', detail: 'dv',
    r: ['Dolby Vision', 'Share of the 4K files with Dolby Vision, split by the layer under it (HDR10, HDR10+, none).'] },
  { id: 'p-lossless', def: true, kind: 'pct', name: 'Lossless audio', props: ['lossless'], base: 'disk', color: 'teal', detail: 'audio',
    r: ['Lossless audio', 'TrueHD, DTS-HD MA, DTS:X, FLAC, PCM and ALAC, split by codec.'] },
  { id: 'p-atmos', def: true, kind: 'pct', name: 'Atmos', props: ['atmos'], base: 'disk', color: 'sky', detail: 'audio',
    r: ['Atmos', 'Files with Dolby Atmos, split by the codec it rides on.'] },
  { id: 'p-dv-lossless', def: 'radarr', kind: 'pct', name: 'DV and lossless', props: ['dv', 'lossless'], base: 'uhd', color: 'pink',
    r: ['DV and lossless', 'The 4K files with both Dolby Vision and lossless audio.'] },
  { id: 'p-remux', def: 'radarr', kind: 'pct', name: 'Remux', props: ['remux'], base: 'disk', color: 'green', detail: 'res',
    r: ['Remux', 'Untouched copies of the disc, split by resolution.'] },
  { id: 'p-web', def: 'sonarr', kind: 'pct', name: 'WEB', props: ['web'], base: 'disk', color: 'orange', detail: 'res',
    r: ['WEB', 'Files from streaming services, split by resolution.'] },
  { id: 'p-hdr', kind: 'pct', name: 'HDR', props: ['hdr'], base: 'disk', color: 'orange', detail: 'hdr',
    r: ['HDR', 'Files with any HDR, split by type.'] },
  { id: 'naming', def: true, kind: 'naming', color: 'teal',
    r: ['Rename', 'Automatic rename and its next run, and whether the naming changed since the files were last checked.'] },
  { id: 'profiles', def: true, kind: 'profiles', metric: 'disk',
    r: ['Per profile', 'Titles per quality profile, on disk and missing. Profiles clonarr syncs are marked.'] },
  { id: 'res-src', def: true, kind: 'bars', bars: ['resolution', 'source', 'hdr', 'audio', 'score'], name: '',
    r: ['Breakdown of the files', 'How the files on disk split up by resolution, source, HDR, audio and score against the profile.'] },
  { id: 'cutoff', kind: 'profiles', metric: 'cutoff',
    r: ['Cutoff per profile', 'Per quality profile: files at the cutoff, and files the Arr would still upgrade.'] },
  { id: 'recent', kind: 'recent', color: 'green',
    r: ['Recent upgrades', 'What Upgrade Search grabbed the last 7 days, with the old and new score.'] },
];
// The standard page per app: def true is on both, 'radarr' or 'sonarr' on one.
const defaultCards = app => PRESETS.filter(p => p.def === true || p.def === app).map(normCard);

function normCard(c) {
  const out = { match: 'all', name: '', ...c };
  ['props', 'tags', 'notProps', 'notTags'].forEach(k => { if (!Array.isArray(out[k])) out[k] = []; });
  delete out.def; delete out.radarrOnly; delete out.r; delete out.s;
  if (!out.kind || out.kind === 'pct') { out.kind = 'pct'; out.base = out.base || 'disk'; out.color = out.color || 'purple'; }
  if (out.kind === 'bars' && !Array.isArray(out.bars)) out.bars = BAR_KEYS.map(b => b.key);
  if (out.kind === 'num') { out.set = out.set || 'all'; out.show = out.show || 'count'; out.color = out.color || 'app'; }
  if (out.kind === 'profiles') out.metric = out.metric || 'disk';
  return out;
}
const saveQueue = {};

function errText(e) {
  let msg = String((e && e.message) || e);
  try { msg = JSON.parse(msg).error || msg; } catch (x) { /* plain text */ }
  return msg;
}
async function getJSON(url) {
  const r = await fetch(url);
  const text = await r.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch (e) { data = null; }
  if (!r.ok) {
    const err = new Error((data && data.error) || text.trim() || ('HTTP ' + r.status));
    err.status = r.status;
    throw err;
  }
  return data;
}

export default {
  state: {
    ovEditing: false,
    ovCardsByApp: {},
    ovServerCards: {},
    ovServerLoaded: false,
    ovEditorOpen: false,
    ovEditor: { index: null, advanced: false, tagsOpen: false, tagQuery: '', card: normCard({ id: '', kind: 'pct' }) },
    ovPickerOpen: false,
    ovListOpen: false,
    ovList: { card: normCard({ id: '', kind: 'pct' }), rows: [], query: '' },
    ovGridW: 0,
    ovData: {},       // instance id -> { rows, profiles, fetchedAt, failed }
    ovLoading: {},    // instance id -> true while reading
    ovErrors: {},     // instance id -> message
    ovDataVersion: 0,
    ovNow: Date.now(),
    ovInstanceByApp: {},
    ovDragIndex: null,
    ovDropIndex: null,
    _ovShownApp: '',
    _ovCancelReset: null,
    _ovErrAt: {},     // instance id -> when reading it failed
    ovProfOpen: {},   // card id -> all profiles shown
    // Upgrade Search, rename and recent upgrades, per instance.
    ovUp: {},         // id -> { plan, planError, state, run }
    ovRename: {},     // id -> { auto, offer }
    ovRecent: {},     // id -> events
  },

  methods: {
    ovApp() { return this.activeAppType === 'sonarr' ? 'sonarr' : 'radarr'; },
    ovIsSonarr() { return this.ovApp() === 'sonarr'; },
    ovAppName() { return this.ovIsSonarr() ? 'Sonarr' : 'Radarr'; },
    ovInstances() { return this.instancesOfType(this.ovApp()); },
    ovInstanceId() {
      const app = this.ovApp();
      if (this.ovInstanceByApp[app] === undefined) {
        let saved = '';
        try { saved = localStorage.getItem('clonarr-overview-instance-' + app) || ''; } catch (e) { /* no storage */ }
        this.ovInstanceByApp[app] = saved;
      }
      const id = this.ovInstanceByApp[app];
      return id && this.ovInstances().some(i => i.id === id) ? id : '';
    },
    ovSetInstance(id) {
      this.ovInstanceByApp = { ...this.ovInstanceByApp, [this.ovApp()]: id };
      try { localStorage.setItem('clonarr-overview-instance-' + this.ovApp(), id); } catch (e) { /* no storage */ }
      this.ovEnsureLoaded(false);
    },
    ovScopeInstances() {
      const id = this.ovInstanceId();
      return this.ovInstances().filter(i => !id || i.id === id);
    },
    ovScopeText() {
      const list = this.ovInstances(), id = this.ovInstanceId();
      if (id) return (list.find(i => i.id === id) || {}).name || '';
      return list.length > 1 ? 'all ' + list.length + ' instances' : (list[0] ? list[0].name : '');
    },
    ovInstanceButtons() { const n = this.ovInstances().length; return n >= 2 && n <= 4; },
    ovAllLabel() { return this.ovInstances().length === 2 ? 'Both' : 'All'; },

    ovLib() {
      const insts = this.ovScopeInstances();
      const key = this.ovApp() + '|' + insts.map(i => i.id).join(',') + '|' + this.ovDataVersion;
      if (libMemo.key === key) return libMemo.rows;
      let rows = [];
      insts.forEach(inst => {
        const d = this.ovData[inst.id];
        if (d) d.rows.forEach((r, idx) => rows.push(toItem(r, inst.id, idx)));
      });
      const raw = rows;
      if (!this.ovIsSonarr() && insts.length > 1) rows = mergeByKey(rows);
      libMemo = { key, rows, raw };
      statMemo.clear();
      return rows;
    },

    // Page shown: load the cards once, then read every instance in view
    // that has no data yet (or all of them, on Refresh).
    ovOnShow() {
      // A window opened for the other app would save to this one.
      if (this._ovShownApp !== this.ovApp()) { this.ovCloseDialogs(); this._ovShownApp = this.ovApp(); }
      this.ovStartClock();
      if (!this.ovServerLoaded && !this._ovCardsLoading) {
        this._ovCardsLoading = true;
        getJSON('/api/overview/cards')
          .then(d => { this.ovServerCards = (d && d.cards) || {}; this.ovCardsByApp = {}; this.ovServerLoaded = true; })
          .catch(() => { /* standard cards; tried again next time */ })
          .finally(() => { this._ovCardsLoading = false; });
      }
      this.ovEnsureLoaded(false);
    },
    // Goes up when what was read from an instance is dropped: an answer asked
    // for before that is not used.
    ovEpoch(id) { return (this._ovEpoch || {})[id] || 0; },
    // Drops everything read from one instance.
    ovForget(id) {
      this._ovEpoch = { ...(this._ovEpoch || {}), [id]: this.ovEpoch(id) + 1 };
      for (const k of ['ovLoading', 'ovData', 'ovErrors', 'ovUp', 'ovRename', 'ovRecent']) {
        const m = { ...this[k] }; delete m[id]; this[k] = m;
      }
      const at = this._ovSideAt || {};
      for (const k of ['u', 'n', 'r']) delete at[k + id];
      this.ovDataVersion++;
    },
    ovEnsureLoaded(force) {
      if (this.currentSection !== 'overview') return;
      this.ovScopeInstances().forEach(inst => {
        this.ovLoadSide(inst.id, force);
        if (this.ovLoading[inst.id]) return;
        // One that could not be read is tried again after a minute.
        if (!force && (this.ovData[inst.id] || (this.ovErrors[inst.id] && Date.now() - (this._ovErrAt[inst.id] || 0) < 60000))) return;
        this.ovLoading = { ...this.ovLoading, [inst.id]: true };
        const errs = { ...this.ovErrors }; delete errs[inst.id]; this.ovErrors = errs;
        this.ovRead(inst.id, force);
      });
    },
    // The server answers {reading:true} while a big library is still being
    // read; ask again until it is done.
    async ovRead(id, force) {
      const epoch = this.ovEpoch(id);
      try {
        let d = await getJSON('/api/overview/' + encodeURIComponent(id) + (force ? '?refresh=1' : ''));
        while (d && d.reading) {
          await new Promise(res => setTimeout(res, 3000));
          d = await getJSON('/api/overview/' + encodeURIComponent(id));
          if (this.ovEpoch(id) !== epoch) return;
        }
        if (this.ovEpoch(id) !== epoch) return;
        this.ovData = { ...this.ovData, [id]: { rows: d.rows || [], profiles: d.profiles || [], fetchedAt: d.fetchedAt, failed: d.failed || 0 } };
        this.ovDataVersion++;
      } catch (e) {
        if (this.ovEpoch(id) !== epoch) return;
        this._ovErrAt[id] = Date.now();
        this.ovErrors = { ...this.ovErrors, [id]: errText(e) };
      } finally {
        if (this.ovEpoch(id) !== epoch) return;
        const l = { ...this.ovLoading }; delete l[id]; this.ovLoading = l;
      }
    },
    // What the Upgrade Search, Rename and Recent cards need, for the cards
    // on the page only.
    // Read again on each visit when older than a minute, and every five while
    // the page stays open.
    ovLoadSide(id, force, age = 60000) {
      const kinds = this.ovCards().map(c => c.kind);
      const at = this._ovSideAt || (this._ovSideAt = {});
      const stale = k => force || !at[k + id] || Date.now() - at[k + id] > age;
      if (kinds.includes('upgrade') && stale('u')) { at['u' + id] = Date.now(); this.ovLoadUpgrade(id, force); }
      else if (kinds.includes('upgrade') && this.ovUp[id] && this.ovUp[id].run && this.ovUp[id].run.running) this.ovFollowRun(id);
      if (kinds.includes('naming') && stale('n')) { at['n' + id] = Date.now(); this.ovLoadRename(id); }
      if (kinds.includes('recent') && stale('r')) { at['r' + id] = Date.now(); this.ovLoadRecent(id); }
    },
    // The settings were saved or a run ended on their own page: read anew on
    // the next visit.
    ovStale(id) {
      for (const k of ['u', 'n', 'r']) delete (this._ovSideAt || {})[k + id];
      if (this.ovUp[id]) this.ovUp = { ...this.ovUp, [id]: { ...this.ovUp[id], planFor: null } };
    },
    // The plan reads the whole library from the Arr, so it is kept for half
    // an hour unless a run ended since.
    async ovLoadUpgrade(id, force) {
      const epoch = this.ovEpoch(id);
      const cur = this.ovUp[id] || {};
      this.ovUp = { ...this.ovUp, [id]: { ...cur, loading: true } };
      const out = { ...cur, loading: false };
      // An instance without Upgrade Search set up has no plan to read. The
      // summary (clonarr's own files, no Arr) says which are set up.
      await this.loadUpgradeSummary(this.ovApp());
      if (this.ovEpoch(id) !== epoch) return;
      const sum = this.ovUpSum(id);
      if (sum && !sum.configured && !sum.error) {
        this.ovUp = { ...this.ovUp, [id]: { loading: false, state: null, run: null, plan: null, planError: 'setup' } };
        return;
      }
      try { out.state = await getJSON('/api/instances/' + encodeURIComponent(id) + '/upgrade/state'); } catch (e) { out.state = null; }
      try { out.run = await getJSON('/api/instances/' + encodeURIComponent(id) + '/upgrade/run'); } catch (e) { out.run = null; }
      const planFor = out.run ? (out.run.id || '') + '|' + (out.run.finished || '') : '';
      if (force || !cur.plan || cur.planFor !== planFor || Date.now() - cur.planAt > 1800000) {
        try { out.plan = await this.fetchUpgradePlan(id, () => this.ovEpoch(id) === epoch); out.planError = ''; }
        catch (e) { out.plan = null; out.planError = e.status === 409 ? 'setup' : errText(e); }
        out.planFor = planFor;
        out.planAt = Date.now();
        // Reading the plan can find when a turn going since before this
        // version began; read the state again to show its count.
        if (out.plan && out.state && !out.state.turnStarted) {
          try { out.state = await getJSON('/api/instances/' + encodeURIComponent(id) + '/upgrade/state'); } catch (e) { /* keep the first */ }
        }
      }
      if (this.ovEpoch(id) !== epoch) return;
      this.ovUp = { ...this.ovUp, [id]: out };
      if (out.run && out.run.running) this.ovFollowRun(id);
    },
    // While a search runs, follow it every few seconds; when it ends, read
    // the turn again.
    ovFollowRun(id) {
      if (this._ovFollow && this._ovFollow[id]) return;
      this._ovFollow = { ...(this._ovFollow || {}), [id]: true };
      const epoch = this.ovEpoch(id);
      const tick = async () => {
        if (this.currentSection !== 'overview' || this.ovEpoch(id) !== epoch) { this._ovFollow[id] = false; return; }
        let run = null;
        try { run = await getJSON('/api/instances/' + encodeURIComponent(id) + '/upgrade/run'); } catch (e) { run = null; }
        if (this.ovEpoch(id) !== epoch) { this._ovFollow[id] = false; return; }
        this.ovUp = { ...this.ovUp, [id]: { ...(this.ovUp[id] || {}), run } };
        if (run && run.running) { setTimeout(tick, 3000); return; }
        this._ovFollow[id] = false;
        this.ovLoadUpgrade(id);
        if (this.ovCards().some(c => c.kind === 'recent')) this.ovLoadRecent(id);
      };
      setTimeout(tick, 3000);
    },
    async ovLoadRename(id) {
      const epoch = this.ovEpoch(id);
      const out = { loaded: true };
      try { out.auto = await getJSON('/api/instances/' + encodeURIComponent(id) + '/rename/auto'); } catch (e) { out.auto = null; }
      try { out.offer = ((await getJSON('/api/instances/' + encodeURIComponent(id) + '/rename/offer')) || {}).offer || null; } catch (e) { out.offer = null; }
      if (this.ovEpoch(id) !== epoch) return;
      this.ovRename = { ...this.ovRename, [id]: out };
    },
    async ovLoadRecent(id) {
      const epoch = this.ovEpoch(id);
      let ev = [];
      try { ev = await getJSON('/api/instances/' + encodeURIComponent(id) + '/upgrade/history') || []; } catch (e) { ev = []; }
      if (this.ovEpoch(id) !== epoch) return;
      this.ovRecent = { ...this.ovRecent, [id]: ev };
    },

    ovIsLoading() { return this.ovScopeInstances().some(i => this.ovLoading[i.id]); },
    ovHasData() { return this.ovScopeInstances().some(i => this.ovData[i.id]); },
    ovErrorList() {
      return this.ovScopeInstances().filter(i => this.ovErrors[i.id]).map(i => ({ id: i.id, name: i.name, msg: this.ovErrors[i.id] }));
    },
    ovFailedText() {
      const n = this.ovScopeInstances().reduce((a, i) => a + ((this.ovData[i.id] || {}).failed || 0), 0);
      return n ? 'The files of ' + n + ' series could not be read, so they are left out. Refresh to try again.' : '';
    },
    ovUpdatedText() {
      if (this.ovIsLoading()) return 'Reading…';
      const times = this.ovScopeInstances().map(i => (this.ovData[i.id] || {}).fetchedAt).filter(Boolean).map(t => Date.parse(t));
      if (!times.length) return '';
      const m = Math.round((this.ovNow - Math.min(...times)) / 60000);
      return m < 1 ? 'Updated just now' : 'Updated ' + m + ' min ago';
    },
    ovRefresh() {
      this.ovEnsureLoaded(true);
    },
    ovStartClock() {
      if (window.__ovClock) return;
      window.__ovClock = setInterval(() => {
        this.ovNow = Date.now();
        if (this.currentSection !== 'overview' || document.hidden) return;
        this.ovScopeInstances().forEach(i => this.ovLoadSide(i.id, false, 300000));
        // An instance that answers again is read without a Refresh.
        if (this.ovErrorList().some(e => this.instanceStatus[e.id] === 'connected')) this.ovEnsureLoaded(false);
      }, 30000);
    },
    // Leaving the page (also with Back) closes its windows.
    ovCloseDialogs() {
      this.ovPickerOpen = this.ovEditorOpen = this.ovListOpen = this.ovEditing = false;
      // Its question about the standard cards too, answered with no.
      const no = this._ovCancelReset;
      if (no) { this._ovCancelReset = null; this.confirmModal = { ...this.confirmModal, show: false }; no(); }
    },

    // --- Cards ---
    ovCards() {
      const app = this.ovApp();
      if (!this.ovServerLoaded) return defaultShown[app] || (defaultShown[app] = defaultCards(app));
      if (!this.ovCardsByApp[app]) {
        const server = this.ovServerCards[app];
        this.ovCardsByApp[app] = Array.isArray(server) ? server.map(normCard) : defaultCards(app);
      }
      return this.ovCardsByApp[app];
    },
    // Saves go one at a time per app; a change made while one is on its way
    // is sent right after it, so the last change wins.
    ovSave(appArg) {
      const app = appArg || this.ovApp();
      if (!this.ovServerLoaded || !this.ovCardsByApp[app]) return;
      const q = saveQueue[app] || (saveQueue[app] = { busy: false, again: false });
      if (q.busy) { q.again = true; return; }
      q.busy = true;
      const body = JSON.stringify(this.ovCardsByApp[app]);
      fetch('/api/overview/cards/' + app, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body })
        .then(async r => {
          if (!r.ok) throw new Error((await r.text()).trim() || ('HTTP ' + r.status));
          this.ovServerCards = { ...this.ovServerCards, [app]: JSON.parse(body) };
        })
        .catch(e => this.showToast('Could not save the Overview cards: ' + errText(e), 'error', 8000))
        .finally(() => {
          q.busy = false;
          if (q.again) { q.again = false; this.ovSave(app); }
        });
      this.ovEnsureLoaded(false);
    },
    async ovReset() {
      const app = this.ovApp();
      const yes = await new Promise(resolve => {
        this._ovCancelReset = () => resolve(false);
        this.confirmModal = { show: true, title: 'Back to the standard cards', message: 'This removes the cards you have added or changed for ' + this.ovAppName() + ', and puts the standard ones back.', confirmLabel: 'Use the standard cards', onConfirm: () => resolve(true), onCancel: () => resolve(false) };
      });
      this._ovCancelReset = null;
      if (!yes) return;
      this.ovCardsByApp[app] = defaultCards(app);
      this.ovSave(app);
    },
    ovIdx(card) { return this.ovCards().indexOf(card); },
    ovHeroCards() { return this.ovCards().filter(c => HERO_KINDS.includes(c.kind)); },
    ovGridCards() { return this.ovCards().filter(c => !HERO_KINDS.includes(c.kind)); },
    ovIsWide(card) { return WIDE_KINDS.includes(card.kind); },
    ovCanEdit(card) { return EDIT_KINDS.includes(card.kind || ''); },
    ovGridStyle() {
      const gap = 12, min = 280;
      if (!this.ovGridW) return {};
      const fit = Math.max(1, Math.floor((this.ovGridW + gap) / (min + gap)));
      let run = 0, longest = 0;
      for (const c of this.ovGridCards()) {
        if (this.ovIsWide(c)) { run = 0; continue; }
        longest = Math.max(longest, ++run);
      }
      if (!longest) return {};
      const rows = Math.ceil(longest / fit);
      return { gridTemplateColumns: `repeat(${Math.ceil(longest / rows)}, minmax(0, 1fr))` };
    },
    ovWatchGrid(el) {
      const set = () => { this.ovGridW = el.clientWidth; };
      set();
      if (window.ResizeObserver) new ResizeObserver(set).observe(el);
    },
    ovColorVar(color) {
      const map = { purple: '--accent-purple', teal: '--accent-teal', app: '--app-color', green: '--accent-green', orange: '--accent-orange-bright', pink: '--accent-pink', sky: '--accent-sky' };
      return 'var(' + (map[color] || '--app-color') + ')';
    },
    ovFmt(n) { return Math.round(n).toLocaleString(); },
    ovPctText(pct) {
      if (pct > 0 && pct < 1) return '<1';
      return pct >= 10 ? Math.round(pct) : (Math.round(pct * 10) / 10);
    },

    // Moving: number-row cards move among themselves, grid cards too.
    ovSameRow(a, b) {
      const cards = this.ovCards();
      return !!cards[a] && !!cards[b] && HERO_KINDS.includes(cards[a].kind) === HERO_KINDS.includes(cards[b].kind);
    },
    ovMoveTarget(i, d) {
      const cards = this.ovCards();
      for (let j = i + d; j >= 0 && j < cards.length; j += d) {
        if (this.ovSameRow(i, j)) return j;
      }
      return -1;
    },
    ovMove(i, d) {
      const cards = this.ovCards();
      const j = this.ovMoveTarget(i, d);
      if (j < 0) return;
      [cards[i], cards[j]] = [cards[j], cards[i]];
      this.ovSave();
    },
    ovRemove(i) { this.ovCards().splice(i, 1); this.ovSave(); },
    ovDragStart(i, ev) {
      this.ovDragIndex = i;
      try { ev.dataTransfer.effectAllowed = 'move'; ev.dataTransfer.setData('text/plain', String(i)); } catch (e) { /* ignore */ }
    },
    ovDragOver(i) { if (this.ovDragIndex !== null) this.ovDropIndex = this.ovSameRow(this.ovDragIndex, i) ? i : null; },
    ovDrop(i) {
      const from = this.ovDragIndex;
      this.ovDragIndex = null; this.ovDropIndex = null;
      if (from === null || from === i || !this.ovSameRow(from, i)) return;
      const cards = this.ovCards();
      const [c] = cards.splice(from, 1);
      cards.splice(i, 0, c);
      this.ovSave();
    },
    ovDragEnd() { this.ovDragIndex = null; this.ovDropIndex = null; },

    // --- Percentage cards ---
    // On Sonarr a card about the files counts episodes; a card of tags
    // alone counts series, since tags sit on the series.
    ovCountsFiles(card) { return (card.props || []).length + (card.notProps || []).length > 0; },
    ovWeight(it, card) { return this.ovIsSonarr() && this.ovCountsFiles(card) ? it.episodes : 1; },
    ovUnit(card, n) {
      if (this.ovIsSonarr()) return this.ovCountsFiles(card) ? (n === 1 ? 'episode' : 'episodes') : 'series';
      return n === 1 ? 'movie' : 'movies';
    },
    ovPickCount(card) { return (card.props || []).length + (card.tags || []).length; },
    ovMatch(it, card) {
      const tests = [
        ...(card.props || []).map(p => PROPS[p] ? PROPS[p].test(it) : false),
        ...(card.tags || []).map(t => it.tags.includes(t)),
      ];
      if (!tests.length) return false;
      const hit = card.match === 'any' ? tests.some(Boolean) : tests.every(Boolean);
      if (!hit) return false;
      if ((card.notProps || []).some(p => PROPS[p] && PROPS[p].test(it))) return false;
      return !(card.notTags || []).some(t => it.tags.includes(t));
    },
    ovStats(card) {
      const lib = this.ovLib();
      const mkey = libMemo.key + '|' + JSON.stringify([card.props, card.tags, card.notProps, card.notTags, card.match, card.base]);
      if (statMemo.has(mkey)) return statMemo.get(mkey);
      if (statMemo.size > 500) statMemo.clear();
      const base = BASES[card.base] || BASES.all;
      let num = 0, den = 0;
      if (this.ovIsSonarr() && !this.ovCountsFiles(card)) {
        const all = new Set(), hit = new Set();
        for (const it of lib) {
          if (!base.test(it)) continue;
          all.add(it.series);
          if (this.ovMatch(it, card)) hit.add(it.series);
        }
        num = hit.size; den = all.size;
      } else {
        for (const it of lib) {
          if (!base.test(it)) continue;
          const w = this.ovWeight(it, card);
          den += w;
          if (this.ovMatch(it, card)) num += w;
        }
      }
      const out = { num, den, pct: den ? (num / den) * 100 : 0 };
      statMemo.set(mkey, out);
      return out;
    },
    ovPctShown(card) { return this.ovStats(card).den ? this.ovPctText(this.ovStats(card).pct) : '–'; },
    ovOfText(card) {
      const s = this.ovStats(card);
      const base = card.base === 'uhd' ? '4K ' : '';
      if (!s.den) return 'No ' + base + this.ovUnit(card, 0) + (card.base === 'disk' ? ' on disk' : '');
      return this.ovFmt(s.num) + ' of ' + this.ovFmt(s.den) + ' ' + base + this.ovUnit(card, s.den);
    },
    ovRuleText(card) {
      const picks = [...(card.props || []).map(p => PROPS[p] ? PROPS[p].label : p), ...(card.tags || []).map(t => 'tag ' + t)];
      const nots = [...(card.notProps || []).map(p => PROPS[p] ? PROPS[p].label : p), ...(card.notTags || []).map(t => 'tag ' + t)];
      let s = picks.join(card.match === 'any' ? ' or ' : ' and ');
      if (nots.length) s += ', not ' + nots.join(' or ');
      return s;
    },
    ovWhatText(card) { return this.ovRuleText(card) + ' · ' + (BASES[card.base] || BASES.all).label; },
    // Chips under a percentage card: the matching files split by source,
    // resolution, HDR type or audio codec.
    ovDetailParts(card) {
      if (!card.detail) return [];
      this.ovLib();
      const mkey = libMemo.key + '|detail|' + JSON.stringify([card.detail, card.detailTags, card.props, card.tags, card.notProps, card.notTags, card.match, card.base]);
      if (statMemo.has(mkey)) return statMemo.get(mkey);
      const base = BASES[card.base] || BASES.all;
      const by = {};
      // Tags: one chip per chosen tag, in the order picked; a title with
      // two of them counts in both.
      if (card.detail === 'tags') {
        const want = card.detailTags || [];
        const n = want.map(() => 0);
        for (const it of this.ovLib()) {
          if (!it.onDisk || !base.test(it) || !this.ovMatch(it, card)) continue;
          want.forEach((t, i) => { if (it.tags.includes(t)) n[i] += this.ovWeight(it, card); });
        }
        const out = want.map((t, i) => ({ label: t, n: n[i] }));
        statMemo.set(mkey, out);
        return out;
      }
      for (const it of this.ovLib()) {
        if (!it.onDisk || !base.test(it) || !this.ovMatch(it, card)) continue;
        const k = card.detail === 'res' ? this.ovResLabel(it)
          : card.detail === 'hdr' ? (HDR_LABELS[hdrGroup(it.hdr)] || 'Unknown')
          : card.detail === 'dv' ? (isDv(it.hdr) ? DV_LABELS[it.hdr] : 'No Dolby Vision')
            : card.detail === 'audio' ? (AUDIO_LABELS[it.audio] || it.audio || 'Unknown') : it.source;
        by[k] = (by[k] || 0) + this.ovWeight(it, card);
      }
      const out = Object.entries(by).sort((a, b) => b[1] - a[1]).map(([label, n]) => ({ label, n }));
      statMemo.set(mkey, out);
      return out;
    },
    ovRingOf(pct) {
      const p = Math.max(0, Math.min(100, pct || 0));
      const c = 2 * Math.PI * 30;
      return { dash: (p / 100) * c + ' ' + c, empty: p === 0 };
    },

    // --- Number cards ---
    ovNumSets() { return NUM_SETS[this.ovApp()]; },
    ovNumSet(card) { return this.ovNumSets().find(x => x.key === card.set) || this.ovNumSets()[0]; },
    ovNumMatch(it, card) {
      if (this.ovPickCount(card)) return this.ovMatch(it, card);
      if ((card.notProps || []).some(p => PROPS[p] && PROPS[p].test(it))) return false;
      return !(card.notTags || []).some(t => it.tags.includes(t));
    },
    ovNumRows(card) {
      const set = this.ovNumSet(card);
      return this.ovLib().filter(it => set.test(it) && this.ovNumMatch(it, card));
    },
    ovNumStats(card) {
      this.ovLib();
      const mkey = libMemo.key + '|num|' + JSON.stringify([card.set, card.show, card.props, card.tags, card.notProps, card.notTags, card.match]);
      if (statMemo.has(mkey)) return statMemo.get(mkey);
      if (statMemo.size > 500) statMemo.clear();
      const rows = this.ovNumRows(card);
      const set = this.ovNumSet(card).key;
      let n;
      if (card.show === 'size') {
        const st = this.ovNumSet(card);
        n = libMemo.raw.filter(it => st.test(it) && this.ovNumMatch(it, card)).reduce((a, it) => a + it.sizeGb, 0);
      } else if (!this.ovIsSonarr()) n = rows.length;
      else if (set === 'file') n = rows.reduce((a, it) => a + it.episodes, 0);
      else if (set === 'missing') n = rows.reduce((a, it) => a + it.miss, 0);
      else n = new Set(rows.map(it => it.series)).size;
      const out = { n };
      statMemo.set(mkey, out);
      return out;
    },
    ovSizeText(gb) { return gb >= 1000 ? (gb / 1000).toFixed(1) + ' TB' : Math.round(gb) + ' GB'; },
    ovNumValue(card) {
      const n = this.ovNumStats(card).n;
      return card.show === 'size' ? this.ovSizeText(n) : this.ovFmt(n);
    },
    ovNumLabel(card) {
      if ((card.name || '').trim()) return card.name.trim();
      const sonarr = this.ovIsSonarr(), set = this.ovNumSet(card).key;
      const rule = this.ovPickCount(card) ? this.ovRuleText(card) : '';
      const words = sonarr
        ? { all: 'series in ' + this.ovScopeText(), file: 'episodes on disk', missing: 'missing episodes', unmon: 'series not monitored' }
        : { all: 'movies in ' + this.ovScopeText(), file: 'on disk', missing: 'missing', waiting: 'not available yet', unmon: 'not monitored' };
      if (card.show === 'size') {
        const head = set === 'all' || set === 'file' ? '' : words[set] + ', ';
        if (rule) return head + 'with ' + rule;
        return head ? head + 'in size' : 'in size';
      }
      if (!rule) return words[set];
      return words[set] + ', ' + rule;
    },

    // --- Breakdown bars ---
    ovBarKeys() { return BAR_KEYS; },
    ovBarsTitle(card) {
      if ((card.name || '').trim()) return card.name.trim();
      return this.ovIsSonarr() ? 'Episodes on disk' : 'Movies on disk';
    },
    ovBreakdowns(card) {
      const want = card && Array.isArray(card.bars) ? card.bars : BAR_KEYS.map(b => b.key);
      const lib = this.ovLib().filter(it => it.onDisk);
      const w = it => (this.ovIsSonarr() ? it.episodes : 1);
      const split = (key, order, labels, colors) => {
        const by = {};
        let total = 0;
        lib.forEach(it => { const k = key(it); by[k] = (by[k] || 0) + w(it); total += w(it); });
        return order.filter(k => by[k]).map(k => ({ key: String(k), label: labels[k] || String(k), n: by[k], pct: by[k] / total * 100, color: colors[k] || '--text-muted-secondary' }));
      };
      // Audio: the known codecs in order, anything else under Other.
      const audioParts = () => {
        const order = [...AUDIO_ORDER, 'Other'];
        const colors = { TrueHD: '--accent-teal', 'DTS-X': '--accent-purple', 'DTS-HD MA': '--accent-green', FLAC: '--accent-sky', PCM: '--accent-mint',
          EAC3: '--accent-orange-bright', DTS: '--accent-orange', AC3: '--accent-pink', AAC: '--accent-red' };
        return split(it => (AUDIO_ORDER.includes(it.audio) ? it.audio : 'Other'), order, AUDIO_LABELS, colors);
      };
      const all = {
        resolution: { key: 'resolution', title: 'Resolution', parts: split(it => it.res, [2160, 1080, 720, 480, 0], { 2160: '4K', 1080: '1080p', 720: '720p', 480: 'SD', 0: 'Unknown' },
          { 2160: '--app-color', 1080: '--accent-sky', 720: '--accent-teal', 480: '--accent-pink' }) },
        source: { key: 'source', title: 'Source', parts: split(it => it.source, ['Remux', 'Bluray', 'WEB', 'TV', 'DVD', 'Other'], {},
          { Remux: '--accent-green', Bluray: '--accent-sky', WEB: '--accent-orange-bright', TV: '--accent-pink', DVD: '--accent-purple' }) },
        hdr: { key: 'hdr', title: 'Video', parts: split(it => hdrGroup(it.hdr) || 'unknown', [...HDR_ORDER, 'unknown'], { ...HDR_LABELS, unknown: 'Unknown' },
          { dv: '--accent-purple', hdr10p: '--accent-teal', hdr10: '--accent-sky', hdr: '--accent-pink', sdr: '--accent-orange-bright' }) },
        audio: { key: 'audio', title: 'Audio', parts: audioParts() },
        score: { key: 'score', title: 'Score', parts: split(it => it.band, [2, 1, 0], BAND_LABELS,
          { 2: '--accent-green', 1: '--accent-sky', 0: '--accent-orange-bright' }) },
      };
      return want.filter(k => all[k]).map(k => all[k]);
    },

    // --- Per profile ---
    // Rows per quality profile. Disk: on disk, missing (monitored, no
    // file) and not monitored with no file. Cutoff: files at the cutoff
    // and files the Arr would still upgrade.
    ovProfileRows(card) {
      const lib = this.ovLib();
      const mkey = libMemo.key + '|prof|' + card.metric;
      if (statMemo.has(mkey)) return statMemo.get(mkey);
      const sonarr = this.ovIsSonarr();
      const profs = {};
      this.ovScopeInstances().forEach(inst => {
        ((this.ovData[inst.id] || {}).profiles || []).forEach(p => {
          profs[inst.id + ':' + p.id] = { ...p, inst: inst.id };
        });
      });
      const by = {};
      const row = it => {
        const p = profs[it.inst + ':' + it.prof] || { name: 'Unknown profile', synced: false, upgrade: true };
        const k = p.name.toLowerCase();
        if (!by[k]) by[k] = { name: p.name, synced: false, upgradeOff: true, a: 0, b: 0, c: 0, series: new Set() };
        const r = by[k];
        if (p.synced) r.synced = true;
        if (p.upgrade) r.upgradeOff = false;
        return r;
      };
      for (const it of lib) {
        const r = row(it);
        if (card.metric === 'cutoff') {
          if (!it.onDisk) continue;
          const n = sonarr ? it.episodes : 1;
          const cut = sonarr ? it.cut : (it.cut > 0 ? 1 : 0);
          r.b += cut; r.a += n - cut;
        } else if (sonarr) {
          r.series.add(it.series);
          r.a += it.episodes; r.b += it.miss;
        } else if (it.onDisk) r.a++;
        else if (it.mon) r.b++;
        else r.c++;
      }
      const rows = Object.values(by).map(r => ({ ...r, total: r.a + r.b + r.c })).filter(r => r.total > 0);
      rows.sort((x, y) => y.total - x.total || x.name.localeCompare(y.name));
      const max = Math.max(...rows.map(x => x.total), 1);
      rows.forEach(r => { r.max = max; });
      statMemo.set(mkey, rows);
      return rows;
    },
    ovProfileShown(card) {
      const rows = this.ovProfileRows(card);
      return this.ovProfOpen[card.id] ? rows : rows.slice(0, 6);
    },
    ovProfileMore(card) { return Math.max(0, this.ovProfileRows(card).length - 6); },
    ovProfileTitle(card) {
      if ((card.name || '').trim()) return card.name.trim();
      return card.metric === 'cutoff' ? 'Cutoff per profile' : 'Per profile';
    },
    ovProfileLegend(card) {
      if (card.metric === 'cutoff') return [{ label: 'At the cutoff', color: '--accent-green' }, { label: 'Still upgraded', color: '--accent-orange-bright' }];
      return [{ label: 'On disk', color: '--app-color' }, { label: 'Missing', color: '--accent-orange-bright' }, ...(this.ovIsSonarr() ? [] : [{ label: 'Not monitored', color: '--text-muted-secondary' }])];
    },
    ovProfileSegs(card, r) {
      const pct = n => n / r.max * 100;
      if (card.metric === 'cutoff') {
        return [{ n: r.a, w: pct(r.a), color: '--accent-green', label: 'At the cutoff' }, { n: r.b, w: pct(r.b), color: '--accent-orange-bright', label: 'Still upgraded' }].filter(s => s.n);
      }
      return [
        { n: r.a, w: pct(r.a), color: '--app-color', label: 'On disk' },
        { n: r.b, w: pct(r.b), color: '--accent-orange-bright', label: 'Missing' },
        { n: r.c, w: pct(r.c), color: '--text-muted-secondary', label: 'Not monitored' },
      ].filter(s => s.n);
    },
    ovProfileCount(card, r) {
      const sonarr = this.ovIsSonarr();
      if (card.metric === 'cutoff') {
        if (r.upgradeOff) return this.ovFmt(r.a + r.b) + ' · upgrades off';
        const pct = r.total ? r.a / r.total * 100 : 0;
        return this.ovPctText(pct) + '% at cutoff';
      }
      if (sonarr) return r.series.size + ' series · ' + this.ovFmt(r.a) + ' ep.';
      return this.ovFmt(r.total);
    },
    ovProfileTip(card, r) {
      const unit = this.ovIsSonarr() || card.metric === 'cutoff' ? (this.ovIsSonarr() ? 'episodes' : 'movies') : 'movies';
      return this.ovProfileSegs(card, r).map(s => s.label + ': ' + this.ovFmt(s.n) + ' ' + unit).join(' · ');
    },

    // --- Upgrade Search card: a ring of how far this turn has come ---
    ovUpFor() { return this.ovScopeInstances().map(i => ({ inst: i, d: this.ovUp[i.id] || {} })); },
    // The Upgrade Search summary entry of an instance, or null while unknown.
    ovUpSum(id) {
      const list = this.upgradeSummary[this.ovApp()];
      return list ? (list.find(e => e.instanceId === id) || null) : null;
    },
    // Which instances the card counts, when it looks at more than one: the
    // ones with Upgrade Search set up.
    ovUpWhich() {
      const scope = this.ovScopeInstances();
      if (scope.length < 2 || !this.upgradeSummary[this.ovApp()]) return '';
      const set = scope.filter(i => { const e = this.ovUpSum(i.id); return e && e.configured; });
      if (!set.length) return '';
      const names = set.length <= 3 ? set.map(i => i.name).join(', ') : set.length + ' instances';
      return set.length === scope.length ? names : names + ' (' + set.length + ' of ' + scope.length + ' set up)';
    },
    ovUpRunning() {
      return this.ovUpFor().find(x => x.d.run && x.d.run.running) || null;
    },
    ovUpValue() {
      let searched = 0, pool = 0, any = false;
      for (const { d } of this.ovUpFor()) {
        if (!d.plan) continue;
        any = true;
        pool += d.plan.pool;
        searched += d.plan.startsOver ? d.plan.pool : d.plan.pool - d.plan.untagged;
      }
      return any ? { searched, pool, pct: pool ? searched / pool * 100 : 0 } : null;
    },
    ovUpSetup() { const l = this.ovUpFor(); return l.length > 0 && l.every(x => x.d.planError === 'setup'); },
    ovUpPct() {
      const v = this.ovUpValue();
      return v && v.pool ? this.ovPctText(v.pct) : '–';
    },
    ovUpOf() {
      const v = this.ovUpValue();
      if (v) return this.ovFmt(v.searched) + ' of ' + this.ovFmt(v.pool) + ' ' + (this.ovIsSonarr() ? 'series' : 'movies') + ' searched this turn';
      if (this.ovUpFor().some(x => x.d.loading)) return 'Reading…';
      if (this.ovUpSetup()) return 'Not set up yet';
      const err = this.ovUpFor().find(x => x.d.planError);
      return err ? 'Could not read: ' + err.d.planError : 'Reading…';
    },
    ovUpWhat() {
      const run = this.ovUpRunning();
      if (run) {
        const r = run.d.run;
        return 'Searching now: ' + (r.current || r.step || 'starting') + (r.total ? ' (' + Math.min(r.done + 1, r.total) + ' of ' + r.total + ')' : '');
      }
      if (this.ovUpSetup()) return 'Set it up under Media Management';
      const next = this.ovUpFor().map(x => x.d.state && x.d.state.nextAuto).filter(Boolean).map(t => Date.parse(t)).sort((a, b) => a - b)[0];
      return next ? 'Next run ' + this.ovWhen(next) : 'Runs when you start it';
    },
    // How many got a better file this turn, summed over the instances the
    // card counts; null until each of them knows when its turn began.
    ovUpUpgraded() {
      let n = null;
      for (const { d } of this.ovUpFor()) {
        if (!d.plan) continue;
        const u = d.state && d.state.turnUpgraded;
        if (typeof u !== 'number') return null;
        n = (n || 0) + u;
      }
      return n;
    },
    ovUpChips() {
      let searched = 0, grabbed = 0, waiting = 0, last = 0;
      for (const { inst, d } of this.ovUpFor()) {
        const r = d.run;
        if (r && !r.never && !r.running) {
          searched += (r.searched || []).length;
          grabbed += new Set((r.grabs || []).map(g => g.itemId)).size;
          last = Math.max(last, Date.parse(r.finished || r.started || '') || 0);
        } else if (r && r.never) {
          // After a restart the run is gone from memory; the summary keeps
          // what the last one came to.
          const l = (this.ovUpSum(inst.id) || {}).last;
          if (l && l.finished) {
            searched += l.searched || 0;
            grabbed += l.grabbed || 0;
            last = Math.max(last, Date.parse(l.finished) || 0);
          }
        }
        waiting += ((d.state && d.state.pending) || []).length;
      }
      const out = [];
      if (last) out.push({ label: 'Last run ' + this.ovAgo(last), n: '' });
      if (last) out.push({ label: 'Searched', n: searched });
      if (last) out.push({ label: 'Grabbed', n: grabbed });
      if (waiting) out.push({ label: 'Waiting to import', n: waiting });
      return out;
    },

    // --- Sync card: a ring of the synced profiles that are up to date ---
    ovSyncRules() {
      const ids = this.ovScopeInstances().map(i => i.id);
      return (this.autoSyncRules || []).filter(r => !r.orphanedAt && ids.includes(r.instanceId));
    },
    ovSyncFailed() { return this.ovSyncRules().filter(r => r.lastSyncError); },
    // The same states as on the Sync Rules page.
    ovSyncIs(state) { return this.ovSyncRules().filter(r => this.v3RuleStatus(r) === state).length; },
    ovSyncOk() { return this.ovSyncIs('ok'); },
    ovSyncPct() {
      const n = this.ovSyncRules().length;
      return n ? this.ovPctText(this.ovSyncOk() / n * 100) : '–';
    },
    ovSyncRingPct() { const n = this.ovSyncRules().length; return n ? this.ovSyncOk() / n * 100 : 0; },
    ovSyncOf() {
      const n = this.ovSyncRules().length;
      if (!n) return 'No profile synced by clonarr yet';
      return this.ovSyncOk() + ' of ' + n + ' ' + (n === 1 ? 'profile' : 'profiles') + ' in sync';
    },
    ovSyncWhat() {
      const rules = this.ovSyncRules();
      if (!rules.length) return 'Add one under Profiles';
      const failed = this.ovSyncFailed().length;
      if (failed) return failed + ' failed on the last sync';
      const pending = this.ovSyncIs('pending'), drift = this.ovSyncIs('out-of-sync'), updates = this.ovSyncIs('updates');
      if (pending) return pending + ' with changes not synced yet';
      if (drift) return drift + ' changed in ' + this.ovAppName() + ' since the last sync';
      if (updates) return updates + ' with guide updates waiting';
      const last = rules.map(r => Date.parse(r.lastSyncTime || '')).filter(n => !isNaN(n)).sort((a, b) => b - a)[0];
      return last ? 'Last sync ' + this.ovAgo(last) : 'In sync';
    },
    ovSyncChips() {
      const name = r => {
        const p = (((this.ovData[r.instanceId] || {}).profiles) || []).find(x => x.id === r.arrProfileId);
        return p ? p.name : 'Profile ' + r.arrProfileId;
      };
      const rules = [...this.ovSyncRules()].sort((a, b) => (b.lastSyncError ? 1 : 0) - (a.lastSyncError ? 1 : 0));
      const out = rules.slice(0, 5).map(r => ({ label: name(r), bad: !!r.lastSyncError, warn: !r.lastSyncError && this.v3RuleStatus(r) !== 'ok' }));
      if (rules.length > 5) out.push({ label: '+ ' + (rules.length - 5) + ' more' });
      return out;
    },
    ovWhen(ms) {
      const d = new Date(ms), now = new Date(this.ovNow);
      const time = this.fmtTime(d, { hour: '2-digit', minute: '2-digit' });
      if (d.toDateString() === now.toDateString()) return time;
      const tomorrow = new Date(now); tomorrow.setDate(now.getDate() + 1);
      if (d.toDateString() === tomorrow.toDateString()) return 'tomorrow ' + time;
      return d.toLocaleDateString([], { weekday: 'short', day: 'numeric', month: 'short' }) + ' ' + time;
    },
    ovGoUpgrade() {
      const id = this.ovInstanceId() || ((this.ovScopeInstances()[0] || {}).id);
      if (id) { this.selectMediaInstance(this.activeAppType, id); this._upgradeRemember(this.activeAppType, id); }
      location.hash = this.navHref('media-management', { mediaTab: 'upgrade' });
    },

    ovAgo(ms) {
      const m = Math.max(0, Math.round((this.ovNow - ms) / 60000));
      if (m < 1) return 'just now';
      if (m < 60) return m + ' min ago';
      const h = Math.round(m / 60);
      if (h < 48) return h + ' h ago';
      return Math.round(h / 24) + ' days ago';
    },
    ovGoSync() { location.hash = this.navHref('profiles', { profileTab: 'sync-rules' }); },

    // --- Rename card ---
    ovRenameFor() { return this.ovScopeInstances().map(i => ({ inst: i, d: this.ovRename[i.id] || {} })); },
    ovRenameNext() {
      const on = this.ovRenameFor().filter(x => x.d.auto && x.d.auto.every);
      return on.map(x => Date.parse(x.d.auto.next || '')).filter(n => !isNaN(n)).sort((a, b) => a - b)[0] || 0;
    },
    ovRenameOn() { return this.ovRenameFor().some(x => x.d.auto && x.d.auto.every); },
    ovRenameOf() {
      if (!this.ovRenameOn()) {
        const list = this.ovRenameFor();
        if (list.some(x => !x.d.loaded)) return 'Reading…';
        if (list.some(x => !x.d.auto)) return 'Could not read the automatic rename setting';
        return 'Automatic rename is off';
      }
      const next = this.ovRenameNext();
      return next ? 'Next automatic rename ' + this.ovWhen(next) : 'Automatic rename is on';
    },
    ovRenameWarn() { return this.ovRenameFor().some(x => x.d.offer && (x.d.offer.formats || []).length); },
    ovRenameWhat() {
      return this.ovRenameWarn() ? 'The naming changed: check the files' : 'No naming change waiting for a check';
    },
    ovGoRename() {
      const id = this.ovInstanceId() || ((this.ovScopeInstances()[0] || {}).id);
      this.goRenamePage(this.activeAppType, id);
    },

    // --- Recent upgrades ---
    ovRecentRows() {
      const since = this.ovNow - 7 * 24 * 3600 * 1000;
      const out = [];
      this.ovScopeInstances().forEach(i => {
        (this.ovRecent[i.id] || []).forEach(e => {
          if (e.k !== 'grab' || Date.parse(e.t) < since) return;
          out.push({ ...e, key: i.id + ':' + e.t + ':' + e.i + ':' + (e.key || '') });
        });
      });
      out.sort((a, b) => Date.parse(b.t) - Date.parse(a.t));
      return out;
    },
    ovRecentScore(e) {
      const o = e.os, n = e.ns;
      if (o == null && n == null) return e.nq || '';
      return (o == null ? '?' : o) + ' → ' + (n == null ? '?' : n);
    },

    // --- Clicking a card ---
    ovCardClick(card) {
      if (this.ovEditing) return;
      if (card.kind === 'upgrade') return this.ovGoUpgrade();
      if (card.kind === 'sync') return this.ovGoSync();
      if (card.kind === 'naming') return this.ovGoRename();
      if (card.kind === 'num' || card.kind === 'pct') return this.ovOpenList(card);
    },
    ovClickable(card) { return ['num', 'pct', 'upgrade', 'sync', 'naming'].includes(card.kind); },
    ovOpenList(card) {
      const base = BASES[card.base] || BASES.all;
      const rows = card.kind === 'num' ? this.ovNumRows(card) : this.ovLib().filter(it => base.test(it) && this.ovMatch(it, card));
      this.ovList = { card, rows, query: '' };
      this.ovListOpen = true;
    },
    ovListTitle(card) { return card.kind === 'num' ? this.ovNumValue(card) + ' ' + this.ovNumLabel(card) : card.name; },
    ovListSub(card) {
      if (card.kind !== 'num') return this.ovOfText(card);
      return this.ovNumSet(card).label + (this.ovPickCount(card) ? ' · ' + this.ovRuleText(card) : '');
    },
    ovListRows() {
      const q = this.ovList.query.trim().toLowerCase();
      const rows = q ? this.ovList.rows.filter(it => it.title.toLowerCase().includes(q)) : this.ovList.rows;
      return rows.slice(0, 300);
    },
    ovListEpisodes(it) {
      const c = this.ovList.card;
      return c.kind === 'num' && c.set === 'missing' ? it.miss : it.episodes;
    },
    ovProfileName(it) {
      const p = (((this.ovData[it.inst] || {}).profiles) || []).find(x => x.id === it.prof);
      return p ? p.name : '';
    },
    ovResLabel(it) { return !it.onDisk ? 'No file' : it.res >= 2160 ? '4K' : it.res ? it.res + 'p' : '?'; },
    ovBandLabel(it) { return it.onDisk ? ['Under minimum', 'Between', 'At cutoff'][it.band] || '' : ''; },

    // --- Add card and the editor ---
    ovPresetList() {
      const cards = this.ovCards(), sonarr = this.ovIsSonarr();
      return PRESETS.filter(p => !(p.radarrOnly && sonarr)).map(p => {
        const text = (sonarr && p.s) ? p.s : p.r;
        let color = p.color ? this.ovColorVar(p.color) : 'var(--app-color)';
        return { id: p.id, title: text[0], desc: text[1], color, onPage: cards.some(c => c.id === p.id) };
      });
    },
    ovAddPreset(p) {
      if (!this.ovServerLoaded) return;
      if (this.ovCards().some(c => c.id === p.id)) return;
      this.ovCards().push(normCard(JSON.parse(JSON.stringify(PRESETS.find(x => x.id === p.id)))));
      this.ovSave();
    },
    ovMakeOwn() { this.ovPickerOpen = false; this.ovOpenEditor(null); },
    ovOpenEditor(i) {
      const src = i == null ? normCard({ id: 'c' + Date.now(), kind: 'pct', base: 'disk', color: 'purple' }) : normCard(this.ovCards()[i]);
      const card = JSON.parse(JSON.stringify(src));
      card.detail = card.detail || '';
      if (!Array.isArray(card.detailTags)) card.detailTags = [];
      this.ovEditor = { index: i, card, advanced: card.notProps.length + card.notTags.length > 0, tagsOpen: card.tags.length > 0, tagQuery: '' };
      this.ovEditorOpen = true;
    },
    ovEditorSetKind(kind) {
      const c = this.ovEditor.card;
      if (kind === c.kind) return;
      c.kind = kind;
      if (kind === 'bars' && (!Array.isArray(c.bars) || !c.bars.length)) c.bars = BAR_KEYS.map(b => b.key);
      if (kind === 'num') { c.set = c.set || 'all'; c.show = c.show || 'count'; c.color = c.color || 'app'; }
      if (kind === 'pct') { c.base = c.base || 'disk'; c.color = c.color || 'purple'; }
      if (kind === 'profiles') c.metric = c.metric || 'disk';
    },
    ovEditorSetNumSet(key) {
      const c = this.ovEditor.card;
      c.set = key;
      if (this.ovNumSet(c).noFile) { c.show = 'count'; c.props = []; c.notProps = []; }
    },
    ovEditorNoFile() { return this.ovEditor.card.kind === 'num' && !!this.ovNumSet(this.ovEditor.card).noFile; },
    ovEditorName() {
      const c = this.ovEditor.card;
      if ((c.name || '').trim()) return c.name.trim();
      if (c.kind === 'bars') return this.ovBarsTitle({});
      if (c.kind === 'profiles') return this.ovProfileTitle(c);
      if (c.kind === 'num') return this.ovNumLabel(c).slice(0, 80);
      return (this.ovRuleText(c) || 'New card').slice(0, 80);
    },
    ovEditorValid() {
      const c = this.ovEditor.card;
      if (c.kind === 'bars') return (c.bars || []).length > 0;
      if (c.kind === 'pct') return this.ovPickCount(c) > 0;
      return true;
    },
    ovPropList() {
      if (this.ovEditorNoFile()) return [];
      return Object.entries(PROPS).map(([k, v]) => ({ key: k, label: v.label, color: 'var(' + v.color + ')' }));
    },
    ovAllTags() {
      const lib = this.ovLib();
      if (tagMemo.lib === lib) return tagMemo.tags;
      const set = new Set();
      lib.forEach(it => it.tags.forEach(t => set.add(t)));
      tagMemo = { lib, tags: [...set].sort() };
      return tagMemo.tags;
    },
    ovEditorTags() {
      const q = (this.ovEditor.tagQuery || '').trim().toLowerCase();
      const c = this.ovEditor.card;
      const all = [...new Set([...c.tags, ...c.notTags, ...this.ovAllTags()])];
      return q ? all.filter(t => t.toLowerCase().includes(q) || c.tags.includes(t) || c.notTags.includes(t)) : all;
    },
    ovTagSummary() {
      const t = this.ovEditor.card.tags;
      if (!t.length) return 'Tags on the ' + (this.ovIsSonarr() ? 'series in Sonarr' : 'movie in Radarr');
      return t.length <= 3 ? t.join(', ') : t.slice(0, 3).join(', ') + ' and ' + (t.length - 3) + ' more';
    },
    // Tags for the chip split: the library's, plus picked ones that are gone
    // from it, so they can still be turned off.
    ovDetailTagChoices() {
      const picked = (this.ovEditor.card && this.ovEditor.card.detailTags) || [];
      return [...new Set([...picked, ...this.ovAllTags()])];
    },
    ovTagColor() { return 'var(' + TAG_COLOR + ')'; },
    ovBaseList() { return Object.entries(BASES).map(([k, v]) => ({ key: k, label: v.label })); },
    ovColorList() { return COLORS; },
    ovToggle(list, v, other) {
      const k = list.indexOf(v);
      if (k >= 0) { list.splice(k, 1); return; }
      list.push(v);
      if (other) { const o = other.indexOf(v); if (o >= 0) other.splice(o, 1); }
    },
    ovDetailList() {
      return [{ key: '', label: 'Nothing' }, { key: 'source', label: 'Source' }, { key: 'res', label: 'Resolution' },
        { key: 'hdr', label: 'HDR type' }, { key: 'dv', label: 'Layer under Dolby Vision' },
        { key: 'audio', label: 'Audio codec' }, { key: 'tags', label: 'Tags you pick' }];
    },
    ovEditorSave() {
      if (!this.ovEditorValid() || !this.ovServerLoaded) return;
      const c = this.ovEditor.card;
      c.name = (c.name || '').trim();
      if (c.kind === 'pct') c.name = this.ovEditorName();
      if (c.kind === 'bars' || c.kind === 'profiles') { c.props = []; c.tags = []; c.notProps = []; c.notTags = []; }
      if (c.kind !== 'num') { delete c.set; delete c.show; }
      if (c.kind !== 'pct' || !c.detail) delete c.detail;
      if (c.detail !== 'tags' || !(c.detailTags || []).length) delete c.detailTags;
      if (c.detail === 'tags' && !c.detailTags) delete c.detail;
      if (c.kind !== 'pct') delete c.base;
      if (c.kind !== 'bars') delete c.bars;
      if (c.kind !== 'profiles') delete c.metric;
      if (c.kind === 'num' && this.ovNumSet(c).noFile) { c.props = []; c.notProps = []; c.show = 'count'; }
      if (!this.ovEditor.advanced) { c.notProps = []; c.notTags = []; }
      // A changed ready-made card becomes the user's own, so Add card can
      // offer the original again.
      const preset = PRESETS.find(p => p.id === c.id);
      if (preset) {
        const what = x => { const n = normCard(x); return JSON.stringify([n.kind, n.props, n.tags, n.notProps, n.notTags, n.match, n.base || '', n.bars || [], n.set || '', n.show || '', n.metric || '', n.detail || '', n.detailTags || []]); };
        if (what(c) !== what(preset)) c.id = 'c' + Date.now();
      }
      const cards = this.ovCards();
      if (this.ovEditor.index == null) cards.push(c); else cards.splice(this.ovEditor.index, 1, c);
      this.ovSave();
      this.ovEditorOpen = false;
    },
  },
};
