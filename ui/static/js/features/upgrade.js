// Upgrade Search: per-instance settings and a preview of what the next run
// would search (Media Management > Upgrade Search). Read only for now: the
// preview asks the Arr, nothing is searched or tagged.

const UPGRADE_LEFT_OUT = [
  ['monitored', 'not matching the monitored setting'],
  ['notWanted', 'not on the Wanted list'],
  ['notOut', 'not released yet'],
  ['tags', 'without any of the tags to search'],
  ['excludeTags', 'with a tag to leave out'],
  ['ignoreTag', 'with the ignore tag'],
  ['profile', 'in another quality profile'],
  ['tooNew', 'released too recently'],
  ['noDate', 'with no release date'],
];

// How long a shown plan is reused by the Search now confirm.
const UPGRADE_PLAN_FRESH = 2 * 60 * 1000;

// History rows shown before "Show all".
const UPGRADE_HISTORY_FIRST = 20;

export default {
  state: {
    upgradeFor: '',
    upgradeLoading: false,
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
    // When the shown plan was read, and with which saved settings.
    _upgradePlanAt: 0,
    _upgradePlanKey: '',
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
    upgradeHistoryOpen: {},
    upgradeRunFilter: 'all',
    upgradeRowOpen: {},
    upgradeHistoryFirst: UPGRADE_HISTORY_FIRST,
    upgradeTagsOpen: false,
    _upgradeSaved: '',
  },
  methods: {
    // Loads the settings when the tab shows a different instance.
    upgradeEnsure(id) {
      if (!id || id === this.upgradeFor || this.upgradeLoading) return;
      this.loadUpgrade(id);
    },

    async loadUpgrade(id) {
      this.upgradeFor = id;
      this.upgradeLoading = true;
      this.upgradePlan = null;
      this.upgradePlanError = '';
      this.upgradePlanLoading = false;
      this._upgradePlanReq = (this._upgradePlanReq || 0) + 1;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/settings');
        if (!resp.ok) throw new Error((await resp.json().catch(() => ({}))).error || resp.statusText);
        const data = await resp.json();
        if (this.upgradeFor !== id) return;
        this.upgradeSet = { ...data.settings, tags: data.settings.tags || [], excludeTags: data.settings.excludeTags || [], qualityProfiles: data.settings.qualityProfiles || [] };
        this.upgradeTagsOpen = this.upgradeSet.tags.length > 0 || this.upgradeSet.excludeTags.length > 0;
        this.upgradeHistoryAll = false;
        this.upgradeHistoryFilter = 'all';
        this.upgradeHistoryOpen = {};
        this.upgradeRunFilter = 'all';
        this.upgradeRowOpen = {};
        this.upgradeConfigured = data.configured;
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
        if (this.upgradeFor === id) {
          this.upgradeSet = null;
          this.showToast('Could not read the upgrade search settings: ' + e.message, 'error', 8000);
        }
      } finally {
        if (this.upgradeFor === id) this.upgradeLoading = false;
      }
    },

    // The form as saved, to tell unsaved changes apart.
    _upgradeFormKey() {
      const f = this.upgradeSet || {};
      const n = (v) => parseInt(v, 10) || 0;
      return JSON.stringify([String(this.upgradeCountInput || '').trim(), f.mode, f.order, f.monitored, n(f.ageDays),
        n(f.maxGrabs), n(f.delaySeconds), (f.searchTag || '').trim().toLowerCase(), (f.ignoreTag || '').trim().toLowerCase(),
        [...(f.tags || [])].sort(), [...(f.excludeTags || [])].sort(), [...(f.qualityProfiles || [])].sort((a, b) => a - b)]);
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
        if (!prev || !run.id || prev.id !== run.id) { this.upgradeRowOpen = {}; this.upgradeRunFilter = 'all'; }
        if (run.running) this._upgradeFollowRun(id);
      } catch (e) { /* shown on the next poll */ }
    },

    async loadUpgradeState(id) {
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/state');
        if (!resp.ok) return;
        const st = await resp.json();
        if (this.upgradeFor === id) this.upgradeState = st;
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
      return !this.upgradeConfirmLoading && !this.upgradePlanLoading && !this.upgradeActiveHere() && !this.upgradePlanError && !!p && !p.skipped && p.searching > 0;
    },

    async startUpgradeRun() {
      const id = this.upgradeFor;
      if (!id || this.upgradeStarting) return;
      this.upgradeStarting = true;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/run', { method: 'POST' });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        this.upgradeConfirm = false;
        if (this.upgradeFor !== id) return;
        this.upgradeRun = data;
        this.upgradeRowOpen = {};
        this.upgradeRunFilter = 'all';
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
            const msg = this.upgradeRunSummary(run);
            const bad = run.stopped || run.failed.length;
            this.showToast('Upgrade search finished: ' + msg, bad ? 'error' : 'success', bad ? 12000 : 6000);
            this.loadUpgradeState(id);
            this.loadUpgradeHistory(id);
            this.loadUpgradePlan();
            this.loadUpgradeActive();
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
          this.upgradeActive = now;
        }
      } catch (e) { /* next poll */ } finally { this._upgradeActiveBusy = false; }
    },

    upgradeActiveName(r) {
      const inst = (this.instances || []).find(i => i.id === r.instanceId);
      return inst ? inst.name : (r.appType === 'sonarr' ? 'Sonarr' : 'Radarr');
    },

    // A run going on the instance shown, started here or elsewhere.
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
      if (this.mediaInstanceId[r.appType] !== r.instanceId) {
        this.mediaInstanceId = { ...this.mediaInstanceId, [r.appType]: r.instanceId };
        const inst = (this.instances || []).find(i => i.id === r.instanceId);
        if (inst) this.testInstance(inst);
        this.loadInstanceQS(r.appType, r.instanceId);
        this.loadInstanceNaming(r.appType);
        this.loadNamingAutoSync(r.appType);
      }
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
      };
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
        this.upgradeSet = { ...data, tags: data.tags || [], excludeTags: data.excludeTags || [], qualityProfiles: data.qualityProfiles || [] };
        this.upgradeConfigured = true;
        this.upgradeCountInput = String(data.count);
        this._upgradeSaved = this._upgradeFormKey();
        this.showToast('Upgrade search settings saved.', 'success', 3000);
        this.loadUpgradePlan();
      } catch (e) {
        this.showToast('Could not save: ' + e.message, 'error', 8000);
      } finally {
        this.upgradeSaving = false;
      }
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
      this.upgradePlanError = '';
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/plan');
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || ('The instance did not answer in time (' + resp.status + ')'));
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
        if (current()) this.upgradePlanLoading = false;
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

    // The tag filter, folded: "all", or what is picked.
    upgradeTagsSummary() {
      const s = this.upgradeSet || {};
      const parts = [];
      if ((s.tags || []).length) parts.push('only ' + s.tags.join(', '));
      if ((s.excludeTags || []).length) parts.push('not ' + s.excludeTags.join(', '));
      return parts.length ? parts.join('; ') : 'any tag';
    },

    // History as shown: newest first, and for the same moment what came
    // last first (imported, then grabbed, then searched). A search that
    // grabbed is left out when its grab is in the list: the grab row says it.
    upgradeHistoryList() {
      const rank = { upgrade: 3, 'grab-failed': 3, grab: 2, search: 1 };
      const grabbed = new Set(this.upgradeHistory.filter(e => e.k === 'grab').map(e => e.run + ':' + e.i));
      return this.upgradeHistory
        .map((e, n) => ({ e, n }))
        .filter(x => !(x.e.k === 'search' && (x.e.note || '').startsWith('grabbed') && grabbed.has(x.e.run + ':' + x.e.i)))
        .sort((a, b) => (Date.parse(b.e.t) - Date.parse(a.e.t)) || ((rank[b.e.k] || 0) - (rank[a.e.k] || 0)) || (a.n - b.n))
        .map(x => x.e);
    },

    upgradeHistoryFiltered() {
      const f = this.upgradeHistoryFilter;
      const list = this.upgradeHistoryList();
      return f === 'all' ? list : list.filter(e => e.k === f);
    },

    // One line per event: the score, and a few words.
    upgradeHistoryScore(e) {
      if (e.os === undefined && e.ns === undefined) return '';
      if (e.k === 'search' || e.ns === undefined) return this.upgradeScore(e.os);
      return (e.os !== undefined ? this.upgradeScore(e.os) + ' → ' : '') + this.upgradeScore(e.ns);
    },

    upgradeHistoryShort(e) {
      if (e.k === 'search') {
        const n = e.note || '';
        return n.startsWith('grabbed') ? 'Grabbed an upgrade' : n.charAt(0).toUpperCase() + n.slice(1);
      }
      const q = e.oq && e.nq && e.oq !== e.nq ? e.oq + ' → ' + e.nq : (e.nq || '');
      if (e.k === 'grab') return q;
      if (e.k === 'upgrade') return q ? 'Now ' + q : 'Imported';
      if (e.k === 'grab-failed') return e.note || '';
      return e.note || '';
    },

    upgradeHistoryHasDetail(e) {
      return !!(e.to || e.from);
    },

    upgradeHistoryToggle(e) {
      const k = e.key || (e.t + e.k + e.i);
      this.upgradeHistoryOpen = { ...this.upgradeHistoryOpen, [k]: !this.upgradeHistoryOpen[k] };
    },

    upgradeHistoryIsOpen(e) {
      return !!this.upgradeHistoryOpen[e.key || (e.t + e.k + e.i)];
    },

    upgradeHistoryShown() {
      const list = this.upgradeHistoryFiltered();
      return this.upgradeHistoryAll ? list : list.slice(0, UPGRADE_HISTORY_FIRST);
    },

    upgradeHistoryFilters() {
      const list = this.upgradeHistoryList();
      const n = (k) => list.filter(e => e.k === k).length;
      return [
        { key: 'all', label: 'All', n: list.length },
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
      if (res.outcome !== 'grabbed') return { kind: res.outcome, text: res.note || '' };
      const gs = this.upgradeResultGrabs(res);
      const has = (s) => gs.some(g => g.status === s);
      if (gs.length && gs.every(g => g.status === 'imported')) return { kind: 'imported', text: 'Imported' };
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
        { key: 'nothing', label: 'Nothing better', n: n('nothing') },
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
