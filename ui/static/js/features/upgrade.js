// Upgrade Search: per-instance settings and a preview of what the next run
// would search (Media Management > Upgrade Search). Read only for now: the
// preview asks the Arr, nothing is searched or tagged.

const UPGRADE_LEFT_OUT = [
  ['monitored', 'not matching the monitored setting'],
  ['notWanted', 'not on the Wanted list'],
  ['notOut', 'not released yet'],
  ['tags', 'without any of the tags to search'],
  ['ignoreTag', 'with the ignore tag'],
  ['profile', 'in another quality profile'],
  ['tooNew', 'released too recently'],
  ['noDate', 'with no release date'],
];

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
    upgradeRun: null,
    upgradeConfirm: false,
    upgradeStarting: false,
    upgradeState: null,
    _upgradeRunPoll: null,
    upgradeHistory: [],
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
        this.upgradeSet = { ...data.settings, tags: data.settings.tags || [], qualityProfiles: data.settings.qualityProfiles || [] };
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
        [...(f.tags || [])].sort(), [...(f.qualityProfiles || [])].sort((a, b) => a - b)]);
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
    upgradeHistoryWhat(e) {
      const had = (e.oq || e.os !== undefined) ? (e.oq || '?') + ', score ' + this.upgradeScore(e.os) : '';
      if (e.k === 'search') return 'Searched' + (had ? ' (had ' + had + ')' : '') + ': ' + (e.note || '');
      if (e.k === 'grab') return 'Grabbed ' + (e.nq || '?') + ', score ' + this.upgradeScore(e.ns) + (had ? ' (had ' + had + ')' : '') + ': ' + (e.to || '');
      if (e.k === 'upgrade') return 'Imported ' + (e.nq || '?') + ', score ' + this.upgradeScore(e.ns) + (had ? ' (was ' + had + ')' : '') + ': ' + (e.to || '');
      return e.note || e.k;
    },

    upgradeHistoryKind(e) {
      return { search: 'Search', grab: 'Grab', upgrade: 'Upgrade' }[e.k] || e.k;
    },

    // --- Runs ---

    async loadUpgradeRun(id) {
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/run');
        if (!resp.ok) return;
        const run = await resp.json();
        if (this.upgradeFor !== id) return;
        this.upgradeRun = run.never ? null : run;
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

    // The list in the confirm is read fresh, so it is what the run is
    // about to search.
    async upgradeOpenConfirm() {
      const id = this.upgradeFor;
      if (this.upgradeDirty()) return;
      await this.loadUpgradePlan();
      if (this.upgradeFor !== id) return;
      if (!this.upgradePlan || this.upgradePlan.skipped || !this.upgradePlan.searching) return;
      this.upgradeConfirm = true;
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
        this._upgradeFollowRun(id);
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
          }
        } catch (e) { /* next tick */ } finally { busy = false; }
      };
      tick();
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
        this.upgradeSet = { ...data, tags: data.tags || [], qualityProfiles: data.qualityProfiles || [] };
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
      this.upgradePlanLoading = true;
      this.upgradePlanError = '';
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/upgrade/plan');
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || ('The instance did not answer in time (' + resp.status + ')'));
        if (current()) this.upgradePlan = data;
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
