// Upgrade Search: per-instance settings and a preview of what the next run
// would search (Media Management > Upgrade Search). Read only for now: the
// preview asks the Arr, nothing is searched or tagged.

const UPGRADE_LEFT_OUT = [
  ['title', 'not matching the title filter'],
  ['monitored', 'not matching the monitored setting'],
  ['notWanted', 'not on the Wanted list'],
  ['notOut', 'not released yet'],
  ['tags', 'without any of the tags to search'],
  ['excludeTags', 'with a tag to leave out'],
  ['ignoreTag', 'with the ignore tag'],
  ['profile', 'in another quality profile'],
  ['tooNew', 'released too recently'],
  ['noDate', 'with no release date'],
  ['airing', 'with every season to search still airing'],
];

// How long a shown plan is reused by the Search now confirm.
const UPGRADE_PLAN_FRESH = 2 * 60 * 1000;

// The summary read in flight per app, outside Alpine's reactive state (a
// promise kept there would be wrapped in a proxy).
const upgradeSummaryReads = {};

// History rows shown before "Show all".
const UPGRADE_HISTORY_FIRST = 20;

export default {
  state: {
    upgradeFor: '',
    upgradeLoading: false,
    upgradeLoadError: '',
    upgradeSaving: false,
    upgradeSet: null,
    upgradeConfigured: false,
    upgradeTags: [],
    upgradeProfiles: [],
    upgradeArrError: '',
    upgradeLimits: { maxCount: 500, minDelay: 1 },
    upgradeCountInput: '',
    upgradePlan: null,
    upgradePlanLoading: false,
    upgradePlanError: '',
    _upgradePlanReq: 0,
    _upgradeLoadReq: 0,
    // When the shown plan was read, and with which saved settings.
    _upgradePlanAt: 0,
    _upgradePlanKey: '',
    upgradePlanRead: null, // how far the plan read has come, while it reads
    upgradeRun: null,
    upgradeConfirm: false,
    upgradeConfirmLoading: false,
    // Runs going on any instance, for the sidebar.
    upgradeActive: [],
    _upgradeActiveBusy: false,
    upgradeStarting: false,
    upgradeState: null,
    _upgradeRunPoll: null,
    upgradeHistory: [],
    upgradeHistoryAll: false,
    upgradeHistoryFilter: 'all',
    upgradeSettingsOpen: false,
    upgradeNextAuto: null,
    upgradeHistoryOpen: {},
    upgradeRunFilter: 'all',
    upgradeRowOpen: {},
    // Which history steps and run grabs show every custom format.
    upgradeCfAll: {},
    upgradeHistoryFirst: UPGRADE_HISTORY_FIRST,
    // Which picker is open: 'tags', 'exclude', 'profiles' or ''.
    upgradePick: '',
    _upgradeSaved: '',
    // Every instance of an app, as /api/upgrade/summary lists them.
    upgradeSummary: { radarr: null, sonarr: null },
    // The instance card open on the page, per app ('' = all folded).
    upgradeOpenCard: { radarr: '', sonarr: '' },
    // Search all: the confirm, and the list it would start.
    upgradeAllConfirm: false,
    upgradeAllBusy: false,
    // Show all next runs: one entry per instance, read one after another.
    upgradeNextAll: { open: false, loading: false, items: [] },
    _upgradeNextAllReq: 0,
    // Copy settings from another instance of the same app.
    upgradeCopyFrom: '',
    upgradeCopying: false,
    upgradeCopyNote: '',
  },
  methods: {
    // --- Every instance on one page ---

    // The page shows: read the summary and open the card that was open last,
    // or the only one there is.
    upgradePageEnter(app) {
      // Outside the page's x-effect: what this reads and sets must not make
      // the effect run again.
      queueMicrotask(() => this._upgradePageEnter(app));
    },

    _upgradePageEnter(app) {
      if (!this.upgradeOnPage() || this.activeAppType !== app) return;
      this.loadUpgradeSummary(app);
      const list = this.instancesOfType(app);
      let open = this.upgradeOpenCard[app];
      if (!open) {
        try { open = localStorage.getItem('clonarr-upgrade-open-' + app) || ''; } catch (e) { open = ''; }
        if (!open && list.length === 1) open = list[0].id;
      }
      if (open && !list.some(i => i.id === open)) open = '';
      if (open !== this.upgradeOpenCard[app]) this.upgradeOpenCard = { ...this.upgradeOpenCard, [app]: open };
      if (open) this._upgradeShow(app, open);
    },

    _upgradeShow(app, id) {
      if (this.mediaInstanceId[app] !== id) this.selectMediaInstance(app, id);
      if (this.upgradeFor !== id) return this.loadUpgrade(id);
      return Promise.resolve();
    },

    _upgradeRemember(app, id) {
      this.upgradeOpenCard = { ...this.upgradeOpenCard, [app]: id };
      try { localStorage.setItem('clonarr-upgrade-open-' + app, id); } catch (e) { /* no storage */ }
    },

    // Opens a card, or folds the open one. Opening another while the open
    // one has unsaved changes asks first.
    upgradeToggleCard(inst) {
      const app = this.activeAppType;
      if (this.upgradeOpenCard[app] === inst.id) { this._upgradeRemember(app, ''); return Promise.resolve(false); }
      return this._upgradeOpenCard(inst);
    },

    _upgradeOpenCard(inst) {
      const app = this.activeAppType;
      const go = () => {
        this.upgradeCopyFrom = '';
        this.upgradeCopyNote = '';
        this._upgradeRemember(app, inst.id);
        return this._upgradeShow(app, inst.id).then(() => true);
      };
      if (this.upgradeFor && this.upgradeFor !== inst.id && this.upgradeDirty()) {
        const name = (this.instances.find(i => i.id === this.upgradeFor) || {}).name || 'the open instance';
        return new Promise(resolve => {
          this.confirmModal = {
            show: true, title: 'Unsaved changes',
            message: 'The settings of ' + name + ' have changes that are not saved. Open ' + inst.name + ' and leave them?',
            confirmLabel: 'Leave them', cancelLabel: 'Stay',
            onConfirm: () => { this._upgradeSaved = this._upgradeFormKey(); this.upgradeFor = ''; go().then(resolve); },
            onCancel: () => resolve(false),
          };
        });
      }
      return go();
    },

    async loadUpgradeSummary(app) {
      app = app || this.activeAppType;
      const busy = upgradeSummaryReads;
      if (busy[app]) return busy[app];
      busy[app] = (async () => {
        try {
          const resp = await fetch('/api/upgrade/summary?type=' + encodeURIComponent(app));
          if (resp.ok) this.upgradeSummary = { ...this.upgradeSummary, [app]: (await resp.json()) || [] };
        } catch (e) { /* next poll */ } finally { busy[app] = null; }
      })();
      return busy[app];
    },

    upgradeOnPage() {
      return this.currentSection === 'media-management' && this.getMediaTab(this.activeAppType) === 'upgrade';
    },

    // The summary entry of an instance, or a stand-in until it is read.
    upgradeSum(id) {
      const list = this.upgradeSummary[this.activeAppType] || [];
      return list.find(e => e.instanceId === id) || { instanceId: id, loading: true };
    },

    upgradeBarText() {
      const list = this.instancesOfType(this.activeAppType);
      const sums = list.map(i => this.upgradeSum(i.id));
      const auto = sums.filter(e => e.configured && e.auto).length;
      const n = list.length;
      return n + (n === 1 ? ' instance' : ' instances') + (auto ? ' · ' + auto + ' searching automatically' : '');
    },

    _upgradeTime(t) {
      const d = new Date(t);
      const today = new Date();
      const time = this.fmtTime(d, { hour: '2-digit', minute: '2-digit' });
      if (d.toDateString() === today.toDateString()) return time;
      const y = new Date(today); y.setDate(today.getDate() - 1);
      const t2 = new Date(today); t2.setDate(today.getDate() + 1);
      if (d.toDateString() === y.toDateString()) return 'yesterday ' + time;
      if (d.toDateString() === t2.toDateString()) return 'tomorrow ' + time;
      return d.toLocaleDateString([], { day: 'numeric', month: 'short' }) + ' ' + time;
    },

    // The state pill of a card: [label, class].
    upgradeRowPill(e) {
      if (e.loading) return ['…', 'off'];
      if (e.running) return ['Searching', 'busy'];
      if (e.queued) return ['In line', 'busy'];
      if (!e.configured) return ['Not set up', 'unset'];
      if (this.instanceStatus[e.instanceId] === 'failed') return ['Not reachable', 'bad'];
      return e.auto ? ['On', 'on'] : ['Off', 'off'];
    },

    // What it is doing or last did: [line, second line, is an error].
    upgradeRowNow(e) {
      if (e.loading) return ['', '', false];
      if (e.error) return ['Could not read: ' + e.error, '', true];
      const noun = this.upgradeNoun(true);
      if (e.running) {
        const r = e.running;
        return [r.done + ' of ' + r.total + ' searched · ' + r.grabbed + ' grabbed',
          (r.auto ? 'automatic run, started ' : 'started ') + this._upgradeTime(r.started) + (r.current ? ' · ' + r.current : ''), false];
      }
      if (e.queued) {
        const other = this.upgradeActive.find(x => x.instanceId !== e.instanceId);
        return ['In line' + (e.queued > 1 ? ', number ' + e.queued : ''),
          other ? 'starts when ' + this.upgradeActiveName(other) + ' is done' : 'starts in a moment', false];
      }
      if (e.queueError) return ['Could not start: ' + e.queueError, '', true];
      if (!e.configured) return ['Nothing is searched until it is set up', '', false];
      const l = e.last;
      if (!l) return ['No runs yet', '', false];
      const when = 'Last ' + this._upgradeTime(l.finished || l.started) + (l.auto ? '' : ', by hand');
      if (l.skipped) return [when + ': skipped', l.skipped, false];
      let what = l.searched + ' searched, ' + l.grabbed + ' grabbed' + (l.failed ? ', ' + l.failed + ' failed' : '');
      let sub = '';
      if (l.stopped) sub = 'Stopped: ' + l.stopped;
      else if (l.cancelled) sub = 'Stopped by you';
      return [when + ': ' + what, sub, !!(l.failed || l.stopped)];
    },

    // When it runs: [line, second line].
    upgradeRowWhen(e) {
      if (e.loading || !e.configured) return ['', ''];
      const short = (t) => [...t].length > 40 ? [...t].slice(0, 40).join('') + '…' : t;
      const tf = e.titleFilter ? 'titles containing "' + short(e.titleFilter) + '"' : '';
      if (!e.auto) return ['Search now only', tf];
      const h = e.everyHours === 1 ? 'hour' : e.everyHours + ' hours';
      const line = 'Every ' + h + (e.startAt ? ' from ' + this.clockText(e.startAt) : '') + (e.quietFrom && e.quietTo ? ', not ' + this.clockText(e.quietFrom) + '-' + this.clockText(e.quietTo) : '');
      const sub = (s) => [s, tf].filter(Boolean).join(' · ');
      if (!e.nextAuto) return [line, sub('')];
      if (Date.parse(e.nextAuto) <= Date.now() && !e.running) {
        const other = this.upgradeActive.find(x => x.instanceId !== e.instanceId);
        return [line, sub(other ? 'due, waits for ' + this.upgradeActiveName(other) : 'due, starts within a minute')];
      }
      return [line, sub('next ' + this._upgradeTime(e.nextAuto))];
    },

    // How far the turn is, from the run going or the last one: null when unknown.
    upgradeRowTurn(e) {
      const src = e.running && e.running.pool ? e.running : e.last;
      if (!src || !src.pool) return null;
      const done = src.turnDone ? src.pool : Math.max(src.pool - src.remaining, 0);
      return { text: done.toLocaleString() + ' of ' + src.pool.toLocaleString(), pct: Math.floor(done / src.pool * 100) };
    },

    // The one button on a folded card: [label, what it does].
    upgradeRowAction(e, inst) {
      if (e.loading) return null;
      if (e.running) return ['Stop', () => this.upgradeStopOn(inst.id)];
      if (e.queued) return ['Leave the line', () => this.upgradeUnqueue(inst.id)];
      if (!e.configured) return ['Set up', () => this._upgradeOpenCard(inst)];
      return ['Search now', () => this.upgradeRowSearch(inst)];
    },

    async upgradeRowSearch(inst) {
      const ok = await this._upgradeOpenCard(inst);
      if (ok && this.upgradeFor === inst.id) this.upgradeOpenConfirm();
    },

    async upgradeStopOn(id) {
      await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/run/stop', { method: 'POST' }).catch(() => {});
      this.loadUpgradeSummary();
    },

    async upgradeUnqueue(id) {
      await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/queue', { method: 'DELETE' }).catch(() => {});
      this.loadUpgradeSummary();
    },

    // Puts searches in line; the first starts when nothing is searching.
    async upgradeQueue(ids) {
      const resp = await fetch('/api/upgrade/queue', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ids }),
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) throw new Error(data.error || resp.statusText);
      this.loadUpgradeSummary();
      this.loadUpgradeActive();
      return data;
    },

    // --- Search all ---

    // What Search all would do: the instances it starts and those it leaves out.
    upgradeAllPlan() {
      const go = [], skip = [];
      for (const inst of this.instancesOfType(this.activeAppType)) {
        const e = this.upgradeSum(inst.id);
        let why = '';
        if (e.loading) why = 'not read yet';
        else if (!e.configured) why = 'not set up';
        else if (e.running) why = 'searching now';
        else if (e.queued) why = 'already in line';
        else if (this.instanceStatus[inst.id] === 'failed') why = 'not reachable';
        if (why) skip.push({ inst, why });
        else go.push({ inst, count: e.count });
      }
      return { go, skip, total: go.reduce((a, x) => a + (x.count || 0), 0) };
    },

    upgradeOpenAll() {
      if (this.upgradeDirty()) {
        this.showToast('Save or leave the changes on the open instance first.', 'error', 6000);
        return;
      }
      this.loadUpgradeSummary();
      this.upgradeAllConfirm = true;
    },

    async upgradeStartAll() {
      const plan = this.upgradeAllPlan();
      if (!plan.go.length || this.upgradeAllBusy) return;
      this.upgradeAllBusy = true;
      try {
        const out = await this.upgradeQueue(plan.go.map(x => x.inst.id));
        this.upgradeAllConfirm = false;
        const n = out.queued.length;
        this.showToast(n + (n === 1 ? ' search is' : ' searches are') + ' in line. One runs at a time; the next starts when the one before is done.', 'success', 7000);
        if (out.skipped.length) this.showToast('Left out: ' + out.skipped.map(x => (x.name || x.instanceId) + ' (' + x.why + ')').join(', '), 'error', 9000);
        if (this.upgradeFor) this.loadUpgradeRun(this.upgradeFor);
      } catch (e) {
        this.showToast('Could not start the searches: ' + e.message, 'error', 8000);
      } finally {
        this.upgradeAllBusy = false;
      }
    },

    // --- Show all next runs ---

    // Reads each set-up instance's next run, one after another, so the Arrs
    // are not all asked at once. Reads only.
    async upgradeShowNextAll() {
      const req = ++this._upgradeNextAllReq;
      const list = this.instancesOfType(this.activeAppType);
      this.upgradeNextAll = { open: true, loading: true, items: list.map(inst => ({ id: inst.id, name: inst.name, state: 'waiting', plan: null, error: '', read: null })) };
      const live = () => this._upgradeNextAllReq === req && this.upgradeNextAll.open;
      // Which instances are set up comes from the summary: read it first.
      if (list.some(i => this.upgradeSum(i.id).loading)) await this.loadUpgradeSummary(this.activeAppType);
      for (let k = 0; k < list.length; k++) {
        if (!live()) return;
        // Through the page's own copy, so the dialog follows each change.
        const it = this.upgradeNextAll.items[k];
        const e = this.upgradeSum(it.id);
        if (!e.configured) { it.state = 'unset'; continue; }
        if (this.instanceStatus[it.id] === 'failed') { it.state = 'error'; it.error = 'not reachable'; continue; }
        it.state = 'loading';
        try {
          const data = await this.fetchUpgradePlan(it.id, live, d => { if (live()) it.read = d; });
          if (!live()) return;
          it.plan = data;
          it.state = 'done';
        } catch (err) {
          if (!live()) return;
          it.state = 'error';
          it.error = err.message;
        }
      }
      if (live()) this.upgradeNextAll.loading = false;
    },

    upgradeCloseNextAll() {
      this._upgradeNextAllReq++;
      this.upgradeNextAll = { open: false, loading: false, items: [] };
    },

    // --- Copy settings ---

    upgradeCopySources() {
      return this.instancesOfType(this.activeAppType).filter(i => i.id !== this.upgradeFor && this.upgradeSum(i.id).configured);
    },

    // Fills the open form from another instance of the same app. Tags are
    // matched by name and quality profiles by name; what this instance does
    // not have is left out and named. Nothing is saved.
    async upgradeCopySettings() {
      const src = this.upgradeCopyFrom, id = this.upgradeFor;
      if (!src || !id || !this.upgradeSet || this.upgradeCopying) return;
      this.upgradeCopying = true;
      this.upgradeCopyNote = '';
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(src) + '/upgrade/settings');
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        if (this.upgradeFor !== id) return;
        const from = data.settings || {};
        const srcName = (this.instances.find(i => i.id === src) || {}).name || 'the other instance';
        const missing = [];
        const tagsHere = new Set(this.upgradeTags);
        const keepTags = (list) => (list || []).filter(t => { if (tagsHere.has(t)) return true; missing.push('tag ' + t); return false; });
        const srcProfiles = new Map((data.profiles || []).map(p => [p.id, p.name]));
        const hereByName = new Map(this.upgradeProfiles.map(p => [p.name, p.id]));
        const profiles = [];
        for (const pid of from.qualityProfiles || []) {
          const name = srcProfiles.get(pid);
          if (name !== undefined && hereByName.has(name)) profiles.push(hereByName.get(name));
          else missing.push('quality profile ' + (name || '#' + pid));
        }
        if ((from.qualityProfiles || []).length && data.arrError) missing.push('(the quality profiles of ' + srcName + ' could not be read)');
        this.upgradeSet = {
          ...this.upgradeSet,
          mode: from.mode, order: from.order, monitored: from.monitored, ageDays: from.ageDays || 0,
          maxGrabs: from.maxGrabs || 0, delaySeconds: from.delaySeconds, searchBy: from.searchBy, airing: from.airing, seasonThreshold: from.seasonThreshold || 0,
          auto: !!from.auto, everyHours: from.everyHours, startAt: from.startAt || '', quietFrom: from.quietFrom || '', quietTo: from.quietTo || '',
          searchTag: from.searchTag, ignoreTag: from.ignoreTag || '', titleFilter: from.titleFilter || '', notAllowedFirst: !!from.notAllowedFirst,
          tags: keepTags(from.tags), excludeTags: keepTags(from.excludeTags), qualityProfiles: profiles,
        };
        if (data.configured) this.upgradeCountInput = String(from.count);
        this.upgradeSettingsOpen = true;
        this.upgradeCopyNote = 'Copied from ' + srcName + '. Check them and save.' + (missing.length ? ' Not on this instance, so left out: ' + missing.join(', ') + '.' : '');
      } catch (e) {
        this.showToast('Could not copy the settings: ' + e.message, 'error', 8000);
      } finally {
        this.upgradeCopying = false;
      }
    },

    async loadUpgrade(id) {
      this.upgradePick = '';
      this.upgradeFor = id;
      this.upgradeLoading = true;
      // Nothing of the last instance stays, so it cannot be saved here.
      this.upgradeLoadError = '';
      this.upgradeSet = null;
      this.upgradeRun = null;
      this.upgradeState = null;
      this.upgradeHistory = [];
      this.upgradeNextAuto = null;
      const req = this._upgradeLoadReq = (this._upgradeLoadReq || 0) + 1;
      this.upgradePlan = null;
      this.upgradePlanError = '';
      this.upgradePlanLoading = false;
      this._upgradePlanReq = (this._upgradePlanReq || 0) + 1;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/settings');
        if (!resp.ok) throw new Error((await resp.json().catch(() => ({}))).error || resp.statusText);
        const data = await resp.json();
        if (this._upgradeLoadReq !== req) return;
        this.upgradeSet = { ...data.settings, tags: data.settings.tags || [], excludeTags: data.settings.excludeTags || [], qualityProfiles: data.settings.qualityProfiles || [] };
        this.upgradeHistoryAll = false;
        this.upgradeHistoryFilter = 'all';
        this.upgradeHistoryOpen = {};
        this.upgradeCfAll = {};
        this.upgradeRunFilter = 'all';
        this.upgradeRowOpen = {};
        this.upgradeConfigured = data.configured;
        this.upgradeSettingsOpen = !data.configured;
        this.upgradeNextAuto = data.nextAuto || null;
        this.upgradeCountInput = data.configured ? String(data.settings.count) : '';
        this._upgradeSaved = this._upgradeFormKey();
        this.upgradeHistory = [];
        this.loadUpgradeHistory(id);
        this.upgradeTags = data.tags || [];
        this.upgradeProfiles = data.profiles || [];
        this.upgradeArrError = data.arrError || '';
        this.upgradeLimits = data.limits || this.upgradeLimits;
        this.upgradeRun = null;
        this.upgradeState = null;
        this.loadUpgradeRun(id);
        this.loadUpgradeState(id);
      } catch (e) {
        if (this._upgradeLoadReq === req) {
          this.upgradeSet = null;
          this.upgradeLoadError = e.message || 'no answer';
        }
      } finally {
        if (this._upgradeLoadReq === req) this.upgradeLoading = false;
      }
    },

    // The form as saved, to tell unsaved changes apart.
    _upgradeFormKey() {
      const f = this.upgradeSet || {};
      const n = (v) => parseInt(v, 10) || 0;
      return JSON.stringify([String(this.upgradeCountInput || '').trim(), f.mode, f.order, f.monitored, n(f.ageDays),
        n(f.maxGrabs), n(f.delaySeconds), (f.searchTag || '').trim().toLowerCase(), (f.ignoreTag || '').trim().toLowerCase(),
        [...(f.tags || [])].sort(), [...(f.excludeTags || [])].sort(), [...(f.qualityProfiles || [])].sort((a, b) => a - b),
        f.searchBy || 'seasons', f.airing || 'skip', !!f.auto, n(f.everyHours), f.startAt || '', (f.titleFilter || '').trim(), !!f.notAllowedFirst, n(f.seasonThreshold), f.quietFrom || '', f.quietTo || '']);
    },

    upgradeDirty() {
      return !!this.upgradeSet && this.upgradeConfigured && this._upgradeFormKey() !== this._upgradeSaved;
    },

    async loadUpgradeHistory(id) {
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/history');
        if (!resp.ok) return;
        const list = await resp.json();
        if (this.upgradeFor === id) this.upgradeHistory = list || [];
      } catch (e) { /* not essential */ }
    },

    // One history entry as "what happened" text.
    upgradeHistoryKind(e) {
      return { search: 'Searched', grab: 'Grabbed', upgrade: 'Imported', 'grab-failed': 'Failed' }[e.k] || e.k;
    },

    // --- Runs ---

    async loadUpgradeRun(id) {
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/run');
        if (!resp.ok) return;
        const run = await resp.json();
        if (this.upgradeFor !== id) return;
        const prev = this.upgradeRun;
        this.upgradeRun = run.never ? null : run;
        if (!prev || !run.id || prev.id !== run.id) { this.upgradeRowOpen = {}; this._upgradeCfAllClearRun(); this.upgradeRunFilter = 'all'; }
        if (run.running) this._upgradeFollowRun(id);
      } catch (e) { /* shown on the next poll */ }
    },

    async loadUpgradeState(id) {
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/state');
        if (!resp.ok) return;
        const st = await resp.json();
        if (this.upgradeFor === id) { this.upgradeState = st; this.upgradeNextAuto = st.nextAuto || null; }
      } catch (e) { /* not essential */ }
    },

    // The confirm opens at once. The list shown is reused when it was read
    // in the last UPGRADE_PLAN_FRESH ms with the same saved settings;
    // otherwise it is read again inside the confirm. The run itself always
    // reads the library again before it searches.
    async upgradeOpenConfirm() {
      const id = this.upgradeFor;
      if (!id || this.upgradeDirty()) return;
      this.upgradeConfirm = true;
      const fresh = this.upgradePlan && !this.upgradePlanError && !this.upgradePlanLoading &&
        this._upgradePlanKey === id + '|' + this._upgradeSaved && Date.now() - this._upgradePlanAt < UPGRADE_PLAN_FRESH;
      if (fresh) return;
      this.upgradeConfirmLoading = true;
      try {
        await this.loadUpgradePlan();
      } finally {
        this.upgradeConfirmLoading = false;
      }
      if (this.upgradeFor !== id) this.upgradeConfirm = false;
    },

    upgradeCanSearch() {
      const p = this.upgradePlan;
      return !this.upgradeConfirmLoading && !this.upgradePlanLoading && !this.upgradeActiveHere() && !this.upgradeSum(this.upgradeFor).queued && !this.upgradePlanError && !!p && !p.skipped && (p.searching > 0 || p.tagging > 0);
    },

    // The name of another instance searching now, or ''. One search runs at
    // a time on all instances, so the indexers are not searched twice at once.
    upgradeElsewhere() {
      const r = this.upgradeActive.find(x => x.instanceId !== this.upgradeFor);
      return r ? this.upgradeActiveName(r) : '';
    },

    // Why the start time cannot be saved as it stands, or ''.
    upgradeStartAtProblem() {
      const f = this.upgradeSet;
      if (!f || !f.auto || !f.startAt) return '';
      const h = parseInt(f.everyHours, 10);
      if (!(h >= 1) || 24 % h !== 0) return 'A start time needs an interval that fits a day: 1, 2, 3, 4, 6, 8, 12 or 24 hours.';
      return '';
    },

    // Whether HH:MM falls in the hours automatic runs pause.
    _upgradeInQuiet(f, hhmm) {
      if (!f.quietFrom || !f.quietTo || f.quietFrom === f.quietTo) return false;
      return f.quietFrom < f.quietTo ? hhmm >= f.quietFrom && hhmm < f.quietTo : hhmm >= f.quietFrom || hhmm < f.quietTo;
    },

    // Why the hours automatic runs pause cannot be saved as they stand, or ''.
    upgradeQuietProblem() {
      const f = this.upgradeSet;
      if (!f || !f.auto || (!f.quietFrom && !f.quietTo)) return '';
      if (!f.quietFrom || !f.quietTo) return 'Set both times, or Clear.';
      if (f.quietFrom === f.quietTo) return 'Set two different times.';
      const slots = this._upgradeSlots(f);
      if (slots.length && slots.every(t => this._upgradeInQuiet(f, t))) return 'Every start time falls in these hours, so no automatic run would start.';
      return '';
    },

    upgradeQuietText() {
      const f = this.upgradeSet;
      if (!f || !f.auto || !f.quietFrom || !f.quietTo) return 'For example the evening, when Plex is busy. Search now is not held back.';
      return 'No automatic run starts between ' + this.clockText(f.quietFrom) + ' and ' + this.clockText(f.quietTo) + ' (clonarr\'s time); one still going stops before its next search and the rest waits for the next run. Search now is not held back.';
    },

    // The fixed start times of a day, HH:MM, or [] without a start time.
    _upgradeSlots(f) {
      const h = parseInt(f.everyHours, 10) || 0;
      if (!f.startAt || h < 1 || 24 % h !== 0) return [];
      const [hh, mm] = f.startAt.split(':').map(x => parseInt(x, 10));
      if (isNaN(hh) || isNaN(mm)) return [];
      const pad = (n) => String(n).padStart(2, '0');
      const times = [];
      for (let k = 0; k < 24 / h; k++) times.push(pad((hh + k * h) % 24) + ':' + pad(mm));
      return times;
    },

    // What the automatic-run fields add up to, in one line.
    upgradeScheduleText() {
      const f = this.upgradeSet;
      if (!f || !f.auto) return 'Off: only Search now searches.';
      const h = parseInt(f.everyHours, 10) || 0;
      if (h < 1) return '';
      const hours = h === 1 ? 'hour' : h + ' hours';
      if (!f.startAt) return 'Runs every ' + hours + ', the first ' + (h === 1 ? 'an hour' : hours) + ' after saving.';
      let times = this._upgradeSlots(f);
      if (!times.length) return '';
      if (!this.upgradeQuietProblem()) times = times.filter(t => !this._upgradeInQuiet(f, t));
      if (!times.length) return '';
      times = times.map(t => this.clockText(t));
      if (times.length === 1) return 'Runs every day at ' + times[0] + ' (clonarr\'s time).';
      if (times.length > 6) return 'Runs every ' + hours + ' from ' + times[0] + (f.quietFrom && f.quietTo && !this.upgradeQuietProblem() ? '' : ', round the clock') + ' (clonarr\'s time).';
      return 'Runs at ' + times.slice(0, -1).join(', ') + ' and ' + times[times.length - 1] + ' (clonarr\'s time).';
    },

    upgradeNextAutoText() {
      if (!this.upgradeNextAuto) return '';
      if (Date.parse(this.upgradeNextAuto) <= Date.now()) {
        const other = this.upgradeElsewhere();
        return other ? 'Next automatic run: due, waiting for the search on ' + other + ' to finish.'
          : 'Next automatic run: due, starts within a minute.';
      }
      return 'Next automatic run: ' + this.fmtDateTime(this.upgradeNextAuto) + '.';
    },

    async startUpgradeRun() {
      const id = this.upgradeFor;
      if (!id || this.upgradeStarting) return;
      this.upgradeStarting = true;
      // Another instance is searching: this one waits in line.
      if (this.upgradeElsewhere()) {
        try {
          const out = await this.upgradeQueue([id]);
          if (out.skipped.length) throw new Error(out.skipped[0].why);
          this.upgradeConfirm = false;
          this.showToast(out.started ? 'Searching.' : 'In line: it starts when ' + this.upgradeElsewhere() + ' is done.', 'success', 6000);
          if (out.started) this.loadUpgradeRun(id);
        } catch (e) {
          this.showToast('Could not put the search in line: ' + e.message, 'error', 8000);
        } finally {
          this.upgradeStarting = false;
        }
        return;
      }
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/run', { method: 'POST' });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        this.upgradeConfirm = false;
        if (this.upgradeFor !== id) return;
        this.upgradeRun = data;
        this.upgradeRowOpen = {};
        this._upgradeCfAllClearRun();
        this.upgradeRunFilter = 'all';
        if (this.upgradeHistoryFilter === 'last') this.upgradeHistoryFilter = 'all';
        this._upgradeFollowRun(id);
        this.loadUpgradeActive();
      } catch (e) {
        this.showToast('Could not start the search: ' + e.message, 'error', 8000);
      } finally {
        this.upgradeStarting = false;
      }
    },

    async stopUpgradeRun() {
      const id = this.upgradeFor;
      if (!id) return;
      await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/run/stop', { method: 'POST' }).catch(() => {});
    },

    _upgradeFollowRun(id) {
      if (this._upgradeRunPoll) clearInterval(this._upgradeRunPoll);
      const poll = this._upgradeRunPoll = setInterval(() => tick(), 2000);
      let busy = false;
      const end = () => {
        clearInterval(poll);
        if (this._upgradeRunPoll === poll) this._upgradeRunPoll = null;
      };
      const tick = async () => {
        if (busy || this._upgradeRunPoll !== poll) return;
        if (this.upgradeFor !== id) { end(); return; }
        busy = true;
        try {
          const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/run');
          if (resp.status === 404) { end(); return; }
          if (!resp.ok) return;
          const run = await resp.json();
          if (this.upgradeFor !== id || this._upgradeRunPoll !== poll) return;
          // clonarr restarted mid-run: the run is gone.
          if (run.never) { this.upgradeRun = null; end(); this.loadUpgradeState(id); return; }
          this.upgradeRun = run;
          if (!run.running) {
            end();
            this.ovStale(id);
            const msg = this.upgradeRunSummary(run);
            const bad = run.stopped || run.failed.length;
            this.showToast('Upgrade search finished: ' + msg, bad ? 'error' : 'success', bad ? 12000 : 6000);
            this.loadUpgradeState(id);
            this.loadUpgradeHistory(id);
            this.loadUpgradePlan();
            this.loadUpgradeActive();
            this.loadUpgradeSummary();
          }
        } catch (e) { /* next tick */ } finally { busy = false; }
      };
      tick();
    },

    // --- Runs on any instance (sidebar) ---

    // Reads what is running; clonarr answers from memory, no Arr is asked.
    async loadUpgradeActive() {
      if (this._upgradeActiveBusy) return;
      this._upgradeActiveBusy = true;
      try {
        const resp = await fetch('/api/upgrade/running');
        if (resp.ok) {
          const now = (await resp.json()) || [];
          // A run on the shown instance ended (maybe started in another
          // tab): the list on the page is from before it.
          const was = this.upgradeActive.some(r => r.instanceId === this.upgradeFor);
          if (was && !now.some(r => r.instanceId === this.upgradeFor)) this._upgradePlanAt = 0;
          // A run on another instance ended: this one's automatic run may
          // have been waiting for it, so read its schedule again.
          const elsewhere = l => l.some(r => r.instanceId !== this.upgradeFor);
          if (this.upgradeFor && elsewhere(this.upgradeActive) && !elsewhere(now)) this.loadUpgradeState(this.upgradeFor);
          this.upgradeActive = now;
          if (this.upgradeOnPage()) this.loadUpgradeSummary();
          // A run on the shown instance started elsewhere (another tab):
          // read it so the card shows it and follows it to the end.
          if (this.upgradeFor && !this.upgradeRunningHere() && !this._upgradeRunPoll && now.some(r => r.instanceId === this.upgradeFor)) {
            this.loadUpgradeRun(this.upgradeFor);
          }
        }
      } catch (e) { /* next poll */ } finally { this._upgradeActiveBusy = false; }
    },

    upgradeActiveName(r) {
      const inst = (this.instances || []).find(i => i.id === r.instanceId);
      return inst ? inst.name : (r.appType === 'sonarr' ? 'Sonarr' : 'Radarr');
    },

    // A run going on the instance shown, started here or elsewhere.
    // This page's own run is searching now: the Next run card shows it.
    upgradeRunningHere() {
      return !!(this.upgradeRun && this.upgradeRun.running);
    },

    upgradeActiveHere() {
      return !!(this.upgradeRun && this.upgradeRun.running) || this.upgradeActive.some(r => r.instanceId === this.upgradeFor);
    },

    // "3/10", or "2 running" with more than one.
    upgradeActiveShort() {
      const a = this.upgradeActive;
      if (a.length === 1) return a[0].total ? a[0].done + '/' + a[0].total : 'running';
      return a.length + ' running';
    },

    upgradeActiveTip() {
      const lines = this.upgradeActive.map(r => 'Upgrade search running on ' + this.upgradeActiveName(r) + ': ' +
        r.done + ' of ' + r.total + ' searched' + (r.current ? ', now ' + r.current : '') + '.');
      return lines.join(' ') + ' Click to follow it.';
    },

    // Opens Upgrade Search on the instance the (first) run is on.
    openUpgradeActive() {
      const r = this.upgradeActive[0];
      if (!r) return;
      // Already on the page: open that card here, asking first about
      // unsaved changes on the open one.
      const inst = (this.instances || []).find(i => i.id === r.instanceId);
      if (inst && this.upgradeOnPage() && this.activeAppType === r.appType) {
        if (this.upgradeOpenCard[r.appType] !== inst.id) this._upgradeOpenCard(inst);
        return;
      }
      if (this.pageLeaveGuard(() => this.openUpgradeActive())) return;
      this.selectMediaInstance(r.appType, r.instanceId);
      this._upgradeRemember(r.appType, r.instanceId);
      this.navigateHash(this.navHref('media-management', { appType: r.appType, mediaTab: 'upgrade' }));
    },

    upgradeRunSummary(run) {
      if (!run) return '';
      if (run.skipped) return 'skipped: ' + run.skipped + '.';
      const parts = [run.searched.length + ' searched', run.grabs.length + (run.grabs.length === 1 ? ' grab' : ' grabs')];
      if (run.failed.length) parts.push(run.failed.length + ' failed');
      let out = parts.join(', ') + '.';
      if (run.stopped) out += ' Stopped: ' + run.stopped;
      else if (run.cancelled) out += ' Stopped by you.';
      return out;
    },

    upgradeScore(n) {
      if (n === null || n === undefined) return '?';
      return (n > 0 ? '+' : '') + n.toLocaleString();
    },

    upgradeGrabLine(g) {
      return g.title + (g.episodes ? ' ' + g.episodes : '');
    },

    upgradeToggleTag(label) {
      const t = this.upgradeSet.tags;
      this.upgradeSet.tags = t.includes(label) ? t.filter(x => x !== label) : [...t, label];
    },

    upgradeToggleExclude(label) {
      const t = this.upgradeSet.excludeTags;
      this.upgradeSet.excludeTags = t.includes(label) ? t.filter(x => x !== label) : [...t, label];
    },

    upgradeToggleProfile(id) {
      const p = this.upgradeSet.qualityProfiles;
      this.upgradeSet.qualityProfiles = p.includes(id) ? p.filter(x => x !== id) : [...p, id];
    },

    async saveUpgradeSettings() {
      const id = this.upgradeFor;
      if (!id || !this.upgradeSet) return;
      const count = parseInt(this.upgradeCountInput, 10);
      if (!(count >= 1 && count <= this.upgradeLimits.maxCount)) {
        this.showToast('Set how many to search each run: 1 to ' + this.upgradeLimits.maxCount + '.', 'error', 6000);
        return;
      }
      const body = {
        ...this.upgradeSet,
        count,
        ageDays: parseInt(this.upgradeSet.ageDays, 10) || 0,
        maxGrabs: parseInt(this.upgradeSet.maxGrabs, 10) || 0,
        delaySeconds: parseInt(this.upgradeSet.delaySeconds, 10) || 0,
        everyHours: parseInt(this.upgradeSet.everyHours, 10) || 0,
        startAt: (this.upgradeSet.startAt || '').trim(),
        quietFrom: (this.upgradeSet.quietFrom || '').trim(),
        quietTo: (this.upgradeSet.quietTo || '').trim(),
        titleFilter: (this.upgradeSet.titleFilter || '').trim(),
        seasonThreshold: parseInt(this.upgradeSet.seasonThreshold, 10) || 0,
      };
      delete body.nextAuto;
      this.upgradeSaving = true;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/settings', {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
        });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        if (this.upgradeFor !== id) return;
        this.upgradeNextAuto = data.nextAuto || null;
        delete data.nextAuto;
        this.upgradeSet = { ...data, tags: data.tags || [], excludeTags: data.excludeTags || [], qualityProfiles: data.qualityProfiles || [] };
        this.upgradeConfigured = true;
        this.upgradeCountInput = String(data.count);
        this._upgradeSaved = this._upgradeFormKey();
        this.ovStale(id);
        this.upgradeSettingsOpen = false;
        this.showToast('Upgrade search settings saved.', 'success', 3000);
        this.upgradeCopyNote = '';
        this.loadUpgradeSummary();
        this.loadUpgradePlan();
      } catch (e) {
        this.showToast('Could not save: ' + e.message, 'error', 8000);
      } finally {
        this.upgradeSaving = false;
      }
    },

    // Reads the plan of an instance. The server reads a big library in the
    // background: each request waits a few seconds and then answers
    // {reading: true, progress, seconds} until it is done, so this asks again
    // while live() still wants the answer, and hands each answer to
    // onProgress.
    async fetchUpgradePlan(id, live = () => true, onProgress = null) {
      const url = '/api/instances/' + encodeURIComponent(id) + '/upgrade/plan';
      for (let poll = false; ; poll = true) {
        const resp = await fetch(poll ? url + '?poll=1' : url);
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) {
          const err = new Error(data.error || ('The instance did not answer (' + resp.status + ')'));
          err.status = resp.status;
          throw err;
        }
        if (!data || !data.reading || !live()) return data;
        if (onProgress) onProgress(data);
        await new Promise(res => setTimeout(res, 250));
      }
    },

    // The line under the spinner while a plan is read: the step and how long
    // it has been reading, or fallback before the first answer.
    upgradeReadText(r, fallback) {
      if (!r || !r.progress || !r.progress.step) return fallback;
      const p = r.progress;
      let t = p.step;
      if (!p.total && p.done) t += ': ' + p.done.toLocaleString() + ' ' + p.unit;
      t += '…';
      const s = r.seconds || 0;
      if (s >= 3) t += ' ' + (s >= 60 ? Math.floor(s / 60) + ' min ' + (s % 60) + ' s' : s + ' s');
      return t;
    },

    // Percent done when the step has a known count, else null.
    upgradeReadPct(r) {
      const p = r && r.progress;
      if (!p || !p.total) return null;
      return Math.min(100, Math.floor(((p.done || 0) / p.total) * 100));
    },

    upgradeReadCount(r) {
      const p = r && r.progress;
      if (!p || !p.total) return '';
      return (p.done || 0).toLocaleString() + ' of ' + p.total.toLocaleString() + ' ' + p.unit + ' · ' + this.upgradeReadPct(r) + '%';
    },

    async loadUpgradePlan() {
      const id = this.upgradeFor;
      if (!id) return;
      // A newer request (or an instance switch) makes this one stale.
      const req = (this._upgradePlanReq || 0) + 1;
      this._upgradePlanReq = req;
      const current = () => this._upgradePlanReq === req && this.upgradeFor === id;
      const key = id + '|' + this._upgradeSaved;
      this.upgradePlanLoading = true;
      this.upgradePlanRead = null;
      this.upgradePlanError = '';
      try {
        const data = await this.fetchUpgradePlan(id, current, d => { if (current()) this.upgradePlanRead = d; });
        if (current()) {
          this.upgradePlan = data;
          this._upgradePlanAt = Date.now();
          this._upgradePlanKey = key;
        }
      } catch (e) {
        if (current()) {
          this.upgradePlan = null;
          this.upgradePlanError = e.message;
        }
      } finally {
        if (current()) { this.upgradePlanLoading = false; this.upgradePlanRead = null; }
      }
    },

    upgradeNoun(plural) {
      if (this.activeAppType === 'sonarr') return 'series';
      return plural ? 'movies' : 'movie';
    },

    // How far the current turn is: searched of the pool, and percent.
    upgradeProgress(p) {
      if (!p || !p.pool) return { searched: 0, pool: 0, pct: 0 };
      const searched = p.startsOver ? 0 : p.pool - p.untagged;
      return { searched, pool: p.pool, pct: Math.floor((searched / p.pool) * 100) };
    },

    upgradeProgressText(p) {
      const g = this.upgradeProgress(p);
      const pct = g.searched > 0 && g.pct === 0 ? 'under 1%' : g.pct + '%';
      return 'Already searched this turn: ' + g.searched.toLocaleString() + ' of ' + g.pool.toLocaleString() + ' (' + pct + ')';
    },

    // The quality profile filter in one line.
    upgradeProfilesSummary() {
      const ids = (this.upgradeSet || {}).qualityProfiles || [];
      if (!ids.length) return 'any profile';
      const names = ids.map(id => (this.upgradeProfiles.find(p => p.id === id) || {}).name || '#' + id);
      return names.join(', ');
    },

    // History as shown: one row per search, carrying what came of it (the
    // grab, then the import or the failure), newest change first. A grab or
    // import whose search is not in the log gets a row of its own.
    upgradeHistoryList() {
      if (this._upgradeHistSrc === this.upgradeHistory && this._upgradeHistRows) return this._upgradeHistRows;
      const rank = { search: 1, grab: 2, upgrade: 3, 'grab-failed': 3 };
      const evs = this.upgradeHistory.map((e, n) => ({ e, n, at: Date.parse(e.t) || 0 }))
        .sort((a, b) => (a.at - b.at) || ((rank[a.e.k] || 0) - (rank[b.e.k] || 0)) || (b.n - a.n));
      const dl = (e) => {
        if (e.dl) return e.dl;
        const k = e.key || '';
        if (e.k === 'grab' && k.startsWith('grab:')) return k.slice(5).split(':')[0];
        if (e.k === 'upgrade' && k.startsWith('import:')) return k.slice(7);
        if (e.k === 'grab-failed' && k.startsWith('failed:')) return k.slice(7);
        return '';
      };
      const rows = [];
      const bySearch = {};
      const byDl = {};
      const row = (e) => { const r = { key: (e.key || e.t + e.k) + ':' + e.i, title: e.title, events: [] }; rows.push(r); return r; };
      // Searches first, then grabs, then what came of them: a run logs a
      // grab a moment before its search, so time order alone would split them.
      for (const pass of ['search', 'grab', 'rest']) {
        for (const { e } of evs) {
          const k = e.k === 'search' || e.k === 'grab' ? e.k : 'rest';
          if (k !== pass) continue;
          let r;
          const sk = e.run + ':' + e.i;
          if (e.k === 'search') {
            r = row(e);
            bySearch[sk] = r;
          } else if (e.k === 'grab') {
            r = bySearch[sk] || row(e);
            bySearch[sk] = r;
            const d = dl(e);
            if (d) byDl[d] = r;
          } else {
            const d = dl(e);
            r = (d && byDl[d]) || row(e);
          }
          r.events.push(e);
        }
      }
      // A row's steps: the search, then each grab followed by what came of
      // it (its import or failure), then anything else, each in time order.
      const at = (e) => Date.parse(e.t) || 0;
      for (const r of rows) {
        const byTime = [...r.events].sort((a, b) => at(a) - at(b));
        const after = {};
        const rest = [];
        for (const e of byTime) {
          if (e.k === 'upgrade' || e.k === 'grab-failed') {
            const d = dl(e);
            if (d) { (after[d] = after[d] || []).push(e); continue; }
          }
          rest.push(e);
        }
        const out = byTime.filter(e => e.k === 'search');
        for (const e of rest) {
          if (e.k === 'search') continue;
          out.push(e);
          if (e.k === 'grab' && after[dl(e)]) { out.push(...after[dl(e)]); delete after[dl(e)]; }
        }
        for (const d in after) out.push(...after[d]);
        r.events = out;
        Object.assign(r, this._upgradeRowSummary(r.events));
      }
      rows.sort((a, b) => b.at - a.at);
      this._upgradeHistSrc = this.upgradeHistory;
      this._upgradeHistRows = rows;
      return rows;
    },

    // What a search came to: status (for the filter and colour), time of the
    // last change, score and a few words.
    _upgradeRowSummary(evs) {
      const of = (k) => evs.filter(e => e.k === k);
      const search = of('search')[0];
      const grabs = of('grab'), ups = of('upgrade'), fails = of('grab-failed');
      const last = evs.reduce((a, e) => ((Date.parse(e.t) || 0) >= (Date.parse(a.t) || 0) ? e : a), evs[0]);
      const byTime = [...evs].sort((a, b) => (Date.parse(a.t) || 0) - (Date.parse(b.t) || 0));
      const first = search || evs[0];
      let status = 'search';
      if (grabs.length || ups.length || fails.length) {
        const n = Math.max(grabs.length, 1);
        if (ups.length >= n || (ups.length && ups.length + fails.length >= n)) status = 'upgrade';
        else if (fails.length && ups.length + fails.length >= n) status = 'grab-failed';
        else status = 'grab';
      }
      const end = [...byTime].reverse().find(e => e.k === 'upgrade') || [...byTime].reverse().find(e => e.k === 'grab');
      // A grab's own old score: what the release it brought replaces (a
      // season pack: that season's files), not the whole series' lowest.
      const old = end && end.os !== undefined ? end.os : first.os;
      let score = old === undefined ? '' : this.upgradeScore(old);
      if (end && end.ns !== undefined) score = (old === undefined ? '' : score + ' → ') + this.upgradeScore(end.ns);
      let what = '';
      const q = (e) => [e.note, e.oq && e.nq && e.oq !== e.nq ? e.oq + ' → ' + e.nq : (e.nq || '')].filter(Boolean).join(', ');
      if (status === 'search') {
        what = this.upgradeNote(search && search.note);
      } else if (grabs.length > 1) {
        const waiting = Math.max(grabs.length - ups.length - fails.length, 0);
        what = grabs.length + ' grabbed: ' + [ups.length ? ups.length + ' imported' : '', waiting ? waiting + ' waiting' : '',
          fails.length ? fails.length + ' did not import' : ''].filter(Boolean).join(', ');
      } else if (status === 'grab') {
        what = 'Waiting for import' + (end && q(end) ? ': ' + q(end) : '');
      } else if (status === 'upgrade') {
        what = end && q(end) ? q(end) : '';
      } else {
        what = fails[fails.length - 1].note || '';
      }
      return { status, at: Date.parse(last.t) || 0, t: last.t, score, what };
    },

    upgradeHistoryFiltered() {
      const f = this.upgradeHistoryFilter;
      const list = this.upgradeHistoryList();
      if (f === 'last') return list.filter(r => this._upgradeInLastRun(r));
      return f === 'all' ? list : list.filter(r => r.status === f);
    },

    // A history row the last run touched: searched in it, or a grab of an
    // earlier one that it saw import or fail.
    _upgradeInLastRun(r) {
      const run = this.upgradeRun;
      return !!(run && !run.running && run.id) && r.events.some(e => e.run === run.id);
    },

    upgradeLastRunRows() {
      return this.upgradeHistoryList().filter(r => this._upgradeInLastRun(r)).length;
    },

    upgradeShowLastRun() {
      this.upgradeHistoryFilter = 'last';
      this.upgradeHistoryAll = true;
      const el = document.getElementById('up-history');
      if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' });
    },

    upgradeHistoryHasDetail(r) {
      return r.events.length > 1 || r.events.some(e => e.from || e.to || (e.ocf && e.ocf.length));
    },

    upgradeHistoryToggle(r) {
      this.upgradeHistoryOpen = { ...this.upgradeHistoryOpen, [r.key]: !this.upgradeHistoryOpen[r.key] };
    },

    upgradeHistoryIsOpen(r) {
      return !!this.upgradeHistoryOpen[r.key];
    },

    // One step of a row's story, for the opened row.
    upgradeStepText(e, r) {
      const rel = (q, name) => [q, name].filter(Boolean).join(' · ');
      if (e.k === 'search') {
        // A grab in the same row lists the file it replaces: say it once.
        if (this._upgradeGrabShowsOld(e, r)) {
          const sn = e.note && !e.note.startsWith('grabbed') ? ' ' + this.upgradeNote(e.note) + '.' : '';
          return (e.sr ? e.sr.charAt(0).toUpperCase() + e.sr.slice(1) + '. ' : '') + 'Found a better release.' + sn;
        }
        // A Sonarr search's file count is the whole series', whatever it searched.
        const many = e.of > 1 ? e.of + ' files, lowest: ' : '';
        const had = e.sr && e.of > 1 ? 'the series had ' + many + rel(e.oq, e.from) + (e.os !== undefined ? ', score ' + this.upgradeScore(e.os) : '') : e.from || e.oq ? 'had ' + many + rel(e.oq, e.from) + (e.os !== undefined ? ', score ' + this.upgradeScore(e.os) : '') : 'had no file';
        const n = e.note || '';
        const what = e.sr ? e.sr.charAt(0).toUpperCase() + e.sr.slice(1) + ', ' : '';
        return (what ? what + had : had.charAt(0).toUpperCase() + had.slice(1)) + (n && !n.startsWith('grabbed') ? '. ' + this.upgradeNote(n) : '');
      }
      if (e.k === 'grab') return rel(e.nq, e.to) + ', score ' + this.upgradeScore(e.ns) + (e.note ? ' (' + e.note + ')' : '');
      if (e.k === 'upgrade') {
        const grabbed = r.events.some(g => g.k === 'grab' && g.to === e.to);
        return 'Imported as ' + (grabbed ? (e.nq || '?') : rel(e.nq, e.to)) + ', score ' + this.upgradeScore(e.ns) + (e.note ? ' (' + e.note + ')' : '');
      }
      if (e.k === 'grab-failed') return (e.note || 'Did not import') + (e.to ? ': ' + e.to : '');
      return e.note || '';
    },

    // What a grab replaces: the files it covers, with the lowest-scoring
    // one's quality, score and custom formats.
    upgradeStepOld(e) {
      if (e.k !== 'grab' || !(e.from || e.oq)) return '';
      const rel = [e.oq, e.from].filter(Boolean).join(' · ');
      return 'Replaces ' + (e.of > 1 ? e.of + ' files, lowest: ' : '') + rel + (e.os !== undefined ? ', score ' + this.upgradeScore(e.os) : '');
    },

    // The custom formats shown as a plain list under a step: a search's
    // when no grab in the row shows them, a grab's or import's when there is
    // no old file to compare with.
    upgradeStepCfs(e, r) {
      if (e.k === 'search') return this._upgradeGrabShowsOld(e, r) ? [] : (e.ocf || []);
      if ((e.k === 'grab' || e.k === 'upgrade') && !this.upgradeStepDiff(e, r) && !this._upgradeSameAsGrab(e, r)) return e.ncf || [];
      return [];
    },

    // A grab in the row that replaces the very file (or files) this search
    // had: its Replaces line says the same, so the search need not.
    _upgradeGrabShowsOld(e, r) {
      if (!(e.from || e.oq)) return false;
      return r.events.some(g => g.k === 'grab' && g.from === e.from && g.oq === e.oq && (g.of || 0) === (e.of || 0));
    },

    // An import whose custom formats are the grab's, where the grab already
    // shows them next to the old file.
    _upgradeSameAsGrab(e, r) {
      if (e.k !== 'upgrade') return false;
      const key = cfs => (cfs || []).map(c => c.n + '=' + c.s).sort().join('|');
      return r.events.some(g => g.k === 'grab' && g.to === e.to && key(g.ncf) === key(e.ncf) && !!this.upgradeStepDiff(g, r));
    },

    // A file's custom formats are known when some were kept, or when its
    // score is 0 (no scored formats). Old entries can have a score without
    // the formats behind it: those are not compared.
    _upgradeCfsKnown(cfs, score) {
      return (cfs || []).length > 0 || score === 0;
    },

    _upgradeCfAllClearRun() {
      this.upgradeCfAll = Object.fromEntries(Object.entries(this.upgradeCfAll).filter(([k]) => !k.startsWith('run:')));
    },

    // A grab's or import's custom formats next to the file it replaces.
    upgradeStepDiff(e, r) {
      if (e.k !== 'grab' && e.k !== 'upgrade') return null;
      if (!(e.from || e.oq) || !((e.ocf || []).length || (e.ncf || []).length)) return null;
      if (!this._upgradeCfsKnown(e.ocf, e.os) || !this._upgradeCfsKnown(e.ncf, e.ns)) return null;
      if (this._upgradeSameAsGrab(e, r)) return null;
      return this.upgradeCfDiff(e.ocf, e.ncf, e.os, e.ns);
    },

    // What differs between the old and the new file's custom formats, the
    // biggest effect on the score first. A format the old file had and the
    // new one lacks counts by what losing it does: losing -10,000 is +10,000.
    upgradeCfDiff(oldCfs, newCfs, oldScore, newScore) {
      const o = new Map((oldCfs || []).map(c => [c.n, c.s]));
      const n = new Map((newCfs || []).map(c => [c.n, c.s]));
      const changes = [];
      let same = 0;
      for (const [name, s] of n) {
        if (!o.has(name)) changes.push({ n: name, text: name + ' ' + this.upgradeScore(s) + ' added', d: s });
        else if (o.get(name) !== s) changes.push({ n: name, text: name + ' ' + this.upgradeScore(o.get(name)) + ' → ' + this.upgradeScore(s), d: s - o.get(name) });
        else same++;
      }
      for (const [name, s] of o) {
        if (!n.has(name)) changes.push({ n: name, text: name + ' ' + this.upgradeScore(s) + ' removed', d: -s });
      }
      changes.sort((a, b) => Math.abs(b.d) - Math.abs(a.d) || a.n.localeCompare(b.n));
      const known = v => v !== undefined && v !== null;
      const gain = known(oldScore) && known(newScore) ? newScore - oldScore : null;
      return { changes, same, gain, oldCfs: oldCfs || [], newCfs: newCfs || [] };
    },

    // A last-run grab's custom formats next to the file it replaces; null
    // for grabs from before the scores were kept.
    upgradeGrabDiff(g) {
      if (!(g.oldScored || []).length && !(g.newScored || []).length) return null;
      if (!g.oldQuality && !g.oldRelease) return null;
      if (!this._upgradeCfsKnown(g.oldScored, g.oldScore) || !this._upgradeCfsKnown(g.newScored, g.newScore)) return null;
      return this.upgradeCfDiff(g.oldScored, g.newScored, g.oldScore, g.newScore);
    },

    upgradeCfClass(c) {
      return c.d > 0 ? 'up-cf-gain' : c.d < 0 ? 'up-cf-loss' : '';
    },

    upgradeCfAllOpen(key) {
      return !!this.upgradeCfAll[key];
    },

    upgradeCfAllToggle(key) {
      this.upgradeCfAll = { ...this.upgradeCfAll, [key]: !this.upgradeCfAll[key] };
    },

    // A grab's custom formats: the ones that gave the score, with scores;
    // names only for grabs from before scores were kept.
    upgradeGrabCfs(g, side) {
      const scored = side === 'old' ? g.oldScored : g.newScored;
      if (scored && scored.length) return this.upgradeCfText(scored);
      return ((side === 'old' ? g.oldCfs : g.newCfs) || []).join(', ');
    },

    // A search note as shown. Older entries said "nothing better found".
    upgradeNote(n) {
      n = n || '';
      if (n === 'nothing better found') n = 'no upgrade found';
      return n.charAt(0).toUpperCase() + n.slice(1);
    },

    // What a grab replaces: one file, or for several (a season pack) how
    // many, with the lowest-scoring one's quality, score and release.
    upgradeOldText(g) {
      const n = (g.oldFiles || []).length;
      const lead = n > 1 ? n + ' files, lowest: ' : '';
      return lead + (g.oldQuality || '?') + ' · score ' + this.upgradeScore(g.oldScore) + (g.oldRelease ? ' · ' + g.oldRelease : '');
    },

    // One line for the folded Settings card: the choices that matter most.
    upgradeSettingsSummary() {
      const f = this.upgradeSet;
      if (!f) return '';
      if (!this.upgradeConfigured) return 'not saved yet';
      const sonarr = this.activeAppType === 'sonarr';
      const mode = { all: sonarr ? 'all series' : 'all movies', cutoff: 'below cutoff', missing: 'missing' }[f.mode] || f.mode;
      const order = { title: 'by name', 'added-oldest': 'oldest added first', 'added-newest': 'newest added first', 'score-lowest': 'lowest score first' }[f.order] || f.order;
      const parts = [this.upgradeCountInput + ' per run', mode, order + (f.notAllowedFirst ? ', files not allowed first' : '')];
      if ((f.titleFilter || '').trim()) parts.push('titles containing "' + f.titleFilter.trim() + '"');
      if (sonarr && f.mode !== 'all') parts.push(f.searchBy === 'episodes' ? "like Sonarr's Wanted search" : 'whole seasons');
      if (sonarr && f.mode !== 'missing') parts.push(f.airing === 'search' ? 'airing seasons searched' : 'airing seasons left out');
      if (sonarr && f.mode === 'all' && parseInt(f.seasonThreshold, 10) > 0) parts.push('seasons with ' + parseInt(f.seasonThreshold, 10) + '% monitored');
      if ((f.tags || []).length) parts.push('tags: ' + f.tags.join(', '));
      if ((f.excludeTags || []).length) parts.push('not: ' + f.excludeTags.join(', '));
      if ((f.qualityProfiles || []).length) parts.push(f.qualityProfiles.length + (f.qualityProfiles.length === 1 ? ' profile' : ' profiles'));
      if (parseInt(f.maxGrabs, 10) > 0) parts.push('stop after ' + f.maxGrabs + ' grabs');
      parts.push(f.auto ? 'automatic every ' + f.everyHours + (parseInt(f.everyHours, 10) === 1 ? ' hour' : ' hours') + (f.startAt ? ' from ' + this.clockText(f.startAt) : '') + (f.quietFrom && f.quietTo ? ', not between ' + this.clockText(f.quietFrom) + ' and ' + this.clockText(f.quietTo) : '') : 'manual only');
      return parts.join(' · ');
    },

    // Find for the title filter of the open instance.
    upgradeFindTitle() {
      const inst = this.instances.find(i => i.id === this.upgradeFor);
      if (!inst || !this.upgradeSet) return;
      const id = inst.id;
      this.openTitleFind(inst, this.upgradeSet.titleFilter || '', text => {
        if (this.upgradeFor === id && this.upgradeSet) this.upgradeSet = { ...this.upgradeSet, titleFilter: text };
      });
    },

    upgradeAiringNote(b) {
      const s = b.airingSkipped || [];
      if (!s.length) return '';
      return ' · ' + (s.length === 1 ? 'season ' + s[0] : 'seasons ' + s.join(', ')) + ' left out (still airing)';
    },

    upgradeCfText(cfs) {
      return (cfs || []).map(c => c.n + ' ' + (c.s > 0 ? '+' : '') + c.s.toLocaleString()).join(' · ');
    },

    upgradeHistoryShown() {
      const list = this.upgradeHistoryFiltered();
      return this.upgradeHistoryAll ? list : list.slice(0, UPGRADE_HISTORY_FIRST);
    },

    upgradeHistoryFilters() {
      const list = this.upgradeHistoryList();
      const n = (k) => list.filter(r => r.status === k).length;
      return [
        { key: 'all', label: 'All', n: list.length },
        { key: 'last', label: 'Last run', n: list.filter(r => this._upgradeInLastRun(r)).length },
        { key: 'search', label: 'Searched', n: n('search') },
        { key: 'grab', label: 'Grabbed', n: n('grab') },
        { key: 'upgrade', label: 'Imported', n: n('upgrade') },
        { key: 'grab-failed', label: 'Did not import', n: n('grab-failed') },
      ];
    },

    // --- The last run's searches, one row each ---

    upgradeResultGrabs(res) {
      return ((this.upgradeRun && this.upgradeRun.grabs) || []).filter(g => g.itemId === res.itemId);
    },

    // What a search came to now, following its grabs: kind for the colour,
    // text for the row.
    upgradeResultState(res) {
      if (res.outcome !== 'grabbed') return { kind: res.outcome, text: this.upgradeNote(res.note) };
      const gs = this.upgradeResultGrabs(res);
      const has = (s) => gs.some(g => g.status === s);
      if (gs.length && gs.every(g => g.status === 'imported')) return { kind: 'imported', text: 'Imported' };
      if (gs.length > 1) {
        const n = (st) => gs.filter(g => g.status === st).length;
        const waiting = n('grabbed') + n('stuck');
        const kind = waiting ? 'grabbed' : (n('imported') ? 'imported' : 'failed');
        return { kind, text: gs.length + ' grabbed: ' + [n('imported') ? n('imported') + ' imported' : '', waiting ? waiting + ' waiting' : '',
          n('not-imported') ? n('not-imported') + ' did not import' : ''].filter(Boolean).join(', ') };
      }
      if (has('not-imported')) return { kind: 'failed', text: 'Did not import: ' + (gs.find(g => g.status === 'not-imported').why || '') };
      if (has('stuck')) return { kind: 'grabbed', text: 'Stuck in the queue: ' + (gs.find(g => g.status === 'stuck').why || '') };
      if (gs.length && gs.every(g => !g.download)) return { kind: 'grabbed', text: 'Grabbed (import not followed)' };
      return { kind: 'grabbed', text: 'Grabbed, waiting for import' };
    },

    upgradeResultScore(res, gs) {
      const old = this.upgradeScore(res.score);
      if (res.outcome !== 'grabbed' || !gs.length) return res.score === undefined || res.score === null ? '' : old;
      const g = gs[gs.length - 1];
      const nw = g.status === 'imported' && g.importedScore !== undefined ? g.importedScore : g.newScore;
      return old + ' → ' + this.upgradeScore(nw);
    },

    upgradeGrabStatus(g) {
      if (g.status === 'imported') return 'Imported as ' + (g.importedQuality || '?') + ', score ' + this.upgradeScore(g.importedScore);
      if (g.status === 'not-imported') return 'Did not import: ' + (g.why || '');
      if (g.status === 'stuck') return 'Stuck in the queue: ' + (g.why || '');
      if (!g.download) return 'Grabbed. The instance gave no download id, so the import is not followed.';
      return 'Grabbed, waiting for import. Checked every 10 minutes.';
    },

    upgradeRunRows() {
      const rs = (this.upgradeRun && this.upgradeRun.results) || [];
      const f = this.upgradeRunFilter;
      return rs.map((res, i) => ({ res, i, grabs: this.upgradeResultGrabs(res) }))
        .filter(r => f === 'all' || (f === 'grabbed' ? r.res.outcome === 'grabbed' : r.res.outcome === f));
    },

    upgradeRunFilters() {
      const rs = (this.upgradeRun && this.upgradeRun.results) || [];
      const n = (o) => rs.filter(r => r.outcome === o).length;
      return [
        { key: 'all', label: 'All', n: rs.length },
        { key: 'grabbed', label: 'Grabbed', n: n('grabbed') },
        { key: 'nothing', label: 'No upgrade', n: n('nothing') },
        { key: 'not-done', label: 'Not done', n: n('not-done') },
      ];
    },

    upgradeToggleRow(i) {
      this.upgradeRowOpen = { ...this.upgradeRowOpen, [i]: !this.upgradeRowOpen[i] };
    },

    // While grabs wait to import, the page picks up what the background
    // follow-up found. Memory and file reads in clonarr only.
    async upgradeStatusTick() {
      const id = this.upgradeFor;
      if (!id || document.hidden || this.currentSection !== 'media-management' || this.getMediaTab(this.activeAppType) !== 'upgrade') return;
      if (this.upgradeRun && this.upgradeRun.running) return;
      if (!(this.upgradeState && this.upgradeState.pending && this.upgradeState.pending.length)) return;
      // State first, then the run and history: a follow-up that finished
      // between the reads still shows on the rows.
      await this.loadUpgradeState(id);
      this.loadUpgradeRun(id);
      this.loadUpgradeHistory(id);
    },

    upgradeLeftOutLines(p) {
      if (!p || !p.leftOut) return [];
      const noun = this.upgradeNoun(true);
      return UPGRADE_LEFT_OUT
        .filter(([k]) => p.leftOut[k] > 0)
        .map(([k, what]) => p.leftOut[k].toLocaleString() + ' ' + noun + ' ' + what);
    },

    upgradeLeftOutTotal(p) {
      if (!p || !p.leftOut) return 0;
      return Object.values(p.leftOut).reduce((a, b) => a + b, 0);
    },

    upgradeItemName(b) {
      return b.year && !String(b.title).endsWith('(' + b.year + ')') ? b.title + ' (' + b.year + ')' : b.title;
    },
  },
};
