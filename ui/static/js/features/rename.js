// Rename check: asks Radarr/Sonarr which files and folders it would name
// differently and lists them, with the ones to look at first marked. The
// user can then pick what to rename and start a rename run, which renames
// through the Arr. Both run in the backend; this module polls them.

const RENAME_DEFAULTS = { ignoreCase: false, ignorePunctuation: false, checkParse: true, ignoreTag: '', titleFilter: '' };

export default {
  state: {
    renameOpen: false,
    renameInstanceId: '',
    renameScan: null,
    renameOpts: { ...RENAME_DEFAULTS },
    renameFilter: 'all',
    renameKind: '',
    renameType: '',
    renameSearch: '',
    renameExpanded: {},
    renameStarting: false,
    _renamePoll: null,
    // Picks per item: { 'i<id>': { folder: bool, files: { <fileId>: bool } } }.
    renamePicks: {},
    renamePicksFor: '',
    renameRun: null,
    renameConfirm: false,
    renameRunStarting: false,
    _renameRunPoll: null,
    // A run going on while the check is closed: { instanceId, name, run }.
    renameBg: null,
    _renameBgPoll: null,
    // A naming change not yet followed by a file check, per instance id.
    renameOffers: {},
    // Automatic rename: the saved setting and the form, for the shown instance.
    renameAuto: null,
    renameAutoForm: null,
    renameAutoFor: '',
    _renamePollMissed: 0,
    _renameRunPollMissed: 0,
    renameAutoOpen: false,
    renameAutoSaving: false,
  },
  methods: {
    renameInstanceName() {
      const inst = (this.instances || []).find(i => i.id === this.renameInstanceId);
      return inst ? inst.name : '';
    },

    async loadRenameOffer(id) {
      if (!id) return;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/rename/offer');
        if (!resp.ok) return;
        const data = await resp.json();
        this.renameOffers = { ...this.renameOffers, [id]: data.offer || null };
      } catch (e) { /* the strip shows its plain text */ }
    },

    async loadRenameAuto(id) {
      if (!id) return;
      const app = this.activeAppType, pick = this.mediaPick(app);
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/rename/auto');
        if (!resp.ok) return;
        const a = await resp.json();
        // Both apps' instances are loaded at startup; the row shows one.
        if (this.mediaInstanceId[this.activeAppType] !== id || (this.activeAppType === app && this.mediaPick(app) !== pick)) return;
        this.renameAuto = a;
        this.renameAutoForm = this._renameAutoFormOf(a);
        if (this.renameAutoFor !== id) this.renameAutoOpen = false;
        this.renameAutoFor = id;
      } catch (e) { /* the row stays as it was */ }
    },

    _renameAutoFormOf(a) {
      return { every: a.every || '', max: String(a.max || 50), whole: !!a.whole, ignoreTag: a.ignoreTag || '', what: a.what || '', titleFilter: a.titleFilter || '',
        ignoreCase: !!a.ignoreCase, ignorePunctuation: !!a.ignorePunctuation,
        at: a.at || '04:00', weekday: String(a.weekday || 0), day: String(a.day || 1) };
    },

    renameAutoDirty() {
      const a = this.renameAuto, f = this.renameAutoForm;
      if (!a || !f) return false;
      if ((a.every || '') !== f.every) return true;
      if (!f.every) return false;
      return String(a.max) !== String(f.max).trim() || !!a.whole !== f.whole || (a.ignoreTag || '') !== f.ignoreTag.trim().toLowerCase() || (a.what || '') !== f.what || (a.titleFilter || '') !== f.titleFilter.trim()
        || !!a.ignoreCase !== f.ignoreCase || !!a.ignorePunctuation !== f.ignorePunctuation
        || (a.at || '04:00') !== f.at || String(a.weekday || 0) !== f.weekday || String(a.day || 1) !== String(f.day).trim();
    },

    renameAutoWhen(a) {
      const days = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
      const at = this.clockText(a.at || '04:00');
      if (a.every === 'daily') return 'Daily at ' + at;
      if (a.every === 'weekly') return 'Every ' + days[a.weekday || 0] + ' at ' + at;
      if (a.every === 'monthly') return 'Monthly on day ' + (a.day || 1) + ' at ' + at;
      return '';
    },

    // ", files only" and so on; nothing for folders and files.
    renameWhatNote(what) {
      return { files: ', files only', folders: ', folders only', tba: ', TBA titles only' }[what || ''] || '';
    },

    // ", folder capitals ignored" and so on.
    renameIgnoreNote(a) {
      const what = [a.ignoreCase ? 'capitals' : '', a.ignorePunctuation ? 'punctuation' : ''].filter(Boolean).join(' and ');
      return what ? ', folder ' + what + ' ignored' : '';
    },

    // Find for the check window's title filter.
    renameCheckFindTitle() {
      const inst = this.instances.find(i => i.id === this.renameInstanceId);
      if (!inst) return;
      this.openTitleFind(inst, this.renameOpts.titleFilter, text => {
        if (this.renameInstanceId === inst.id) this.renameOpts = { ...this.renameOpts, titleFilter: text };
      });
    },

    renameAutoSummary() {
      const a = this.renameAuto;
      if (!a || !a.every) return 'Off: files are only renamed when you start it.';
      return this.renameAutoWhen(a) + (a.whole ? ', whole library in batches of ' + a.max : ', at most ' + a.max + ' per run') + this.renameWhatNote(a.what) + (a.titleFilter ? ', titles containing "' + a.titleFilter + '"' : '') + (a.ignoreTag ? ', not tagged ' + a.ignoreTag : '')
        + this.renameIgnoreNote(a) + (a.next ? '. Next: ' + this.fmtDateTime(a.next) : '') + '.';
    },

    async saveRenameAuto(id) {
      const f = this.renameAutoForm;
      if (!id || !f || this.renameAutoSaving) return;
      const max = parseInt(f.max, 10);
      const limit = (this.renameAuto && this.renameAuto.maxLimit) || 200;
      if (!(max >= 1 && max <= limit)) {
        this.showToast('At most 1 to ' + limit + ' per run.', 'error', 6000);
        return;
      }
      this.renameAutoSaving = true;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/rename/auto', {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ every: f.every, max, whole: f.whole, ignoreTag: f.ignoreTag, what: f.what, titleFilter: f.titleFilter, ignoreCase: f.ignoreCase, ignorePunctuation: f.ignorePunctuation, at: f.at,
            weekday: parseInt(f.weekday, 10) || 0, day: f.every === 'monthly' ? (parseInt(f.day, 10) || -1) : 1 }),
        });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        if (this.renameAutoFor !== id) return;
        this.ovStale(id);
        this.renameAuto = data;
        this.renameAutoForm = this._renameAutoFormOf(data);
        this.renameAutoOpen = false;
        this.showToast(data.every ? 'Automatic rename saved.' : 'Automatic rename is off.', 'success', 3000);
      } catch (e) {
        this.showToast('Could not save: ' + e.message, 'error', 8000);
      } finally {
        this.renameAutoSaving = false;
      }
    },

    async dismissRenameOffer(id) {
      this.renameOffers = { ...this.renameOffers, [id]: null };
      await fetch('/api/instances/' + encodeURIComponent(id) + '/rename/offer', { method: 'DELETE' }).catch(() => {});
    },

    renameOfferText(o) {
      if (!o) return '';
      const list = o.formats.length > 2 ? o.formats.length + ' naming formats' : o.formats.join(' and ');
      const g = (o.guide || []).length;
      const by = !g ? '' : g === o.formats.length ? ' by a TRaSH guide update' : ' (' + o.guide.join(', ') + ' by a TRaSH guide update)';
      return list + (o.formats.length === 1 ? ' was' : ' were') + ' changed' + by + ' since ' + new Date(o.since).toLocaleDateString()
        + '. Files already in the library keep their old names; the check shows which would get a new one.';
    },

    async openRenameCheck(appType) {
      const id = this.mediaInstanceId[appType];
      if (id) await this.openRenameCheckFor(id, true);
    },

    // check: start a new check, as the Check files button says. The kept
    // list may be old: files also change outside clonarr.
    async openRenameCheckFor(id, check = false) {
      // The open check takes over following its own run.
      if (this.renameBg && this.renameBg.instanceId === id) this._renameBgStop();
      this.renameInstanceId = id;
      this.renameOpen = true;
      this.renameExpanded = {};
      this.renameFilter = 'all';
      this.renameKind = '';
      this.renameType = '';
      this.renameSearch = '';
      this.renameRun = null;
      this.renameConfirm = false;
      this.renamePicks = {};
      this.renamePicksFor = '';
      await Promise.all([this.renameFetch(), this.renameRunFetch()]);
      if (id !== this.renameInstanceId || !this.renameOpen) return;
      if (check && !(this.renameScan && this.renameScan.running) && !this.renameCheckBlocked()) await this.startRenameCheck();
      else await this._renameRecheck();
    },

    // A list from before a rename is no use: its names are gone and nothing
    // in it can be picked. So it is checked again without being asked.
    async _renameRecheck() {
      const s = this.renameScan;
      if (!this.renameOpen || !s || !s.stale || s.running || this.renameCheckBlocked()) return;
      await this.startRenameCheck();
    },

    // Why a check cannot be started, or '' when it can.
    renameCheckBlocked() {
      if (this.renameRun && this.renameRun.running) return 'A rename run is going';
      const st = this.instanceStatus[this.renameInstanceId];
      if (st === 'failed') return this.renameInstanceName() + ' is not connected';
      return '';
    },

    // Closing the check while a run is going keeps the run going and
    // follows it in the small progress box instead.
    closeRenameCheck() {
      const run = this.renameRun;
      this.renameOpen = false;
      this.renameConfirm = false;
      this._renameStopPoll();
      this._renameRunStopPoll();
      if (run && run.running) this._renameBgFollow(this.renameInstanceId, run);
    },

    // --- A run followed in the background ---

    _renameBgFollow(instanceId, run) {
      const inst = (this.instances || []).find(i => i.id === instanceId);
      this.renameBg = { instanceId, name: inst ? inst.name : '', run };
      if (this._renameBgPoll) return;
      this._renameBgPoll = setInterval(() => this._renameBgTick(), 1500);
      this._renameBgTick();
    },

    _renameBgStop() {
      if (this._renameBgPoll) clearInterval(this._renameBgPoll);
      this._renameBgPoll = null;
      this.renameBg = null;
    },

    async _renameBgTick() {
      const bg = this.renameBg;
      if (!bg) { this._renameBgStop(); return; }
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(bg.instanceId) + '/rename/run');
        if (!resp.ok) throw new Error('HTTP ' + resp.status);
        const run = await resp.json();
        if (this.renameBg !== bg) return;
        if (run.never) { this._renameBgStop(); return; }
        if (run.running) { this.renameBg = { ...bg, run }; return; }
        // Done: say so. A run that stopped keeps the box (in red) until it
        // is opened or closed, so the reason is not missed.
        clearInterval(this._renameBgPoll);
        this._renameBgPoll = null;
        const c = this.renameRunCounts(run);
        const what = this.renameRunSummary(c);
        if (run.stopped) {
          this.renameBg = { ...bg, run };
          this.showToast('Rename run on ' + bg.name + ' stopped: ' + run.stopped, 'error', 12000);
        } else {
          this.renameBg = null;
          this.showToast('Rename run on ' + bg.name + ' finished: ' + what + '.', 'success', 6000);
        }
      } catch (e) {
        // A missed poll is not the end of the run; try again next tick.
      }
    },

    // After a page load: pick up a run that is still going on any instance.
    async renameResumeBackground() {
      for (const inst of this.instances || []) {
        if (inst.type !== 'radarr' && inst.type !== 'sonarr') continue;
        try {
          const resp = await fetch('/api/instances/' + encodeURIComponent(inst.id) + '/rename/run');
          if (!resp.ok) continue;
          const run = await resp.json();
          if (run.running) { this._renameBgFollow(inst.id, run); return; }
        } catch (e) { /* not important enough to report */ }
      }
    },

    renameBgProgress() { return this.renameRunProgress(this.renameBg && this.renameBg.run); },

    async renameFetch() {
      const id = this.renameInstanceId;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/rename/scan');
        if (!resp.ok) throw new Error((await resp.json().catch(() => ({}))).error || 'HTTP ' + resp.status);
        const scan = await resp.json();
        if (id !== this.renameInstanceId) return;
        this._renamePollMissed = 0;
        this.renameScan = scan.never ? null : scan;
        // Each instance keeps the options last used here, else those of its
        // last check (which can be an automatic one), else the defaults.
        this.renameOpts = { ...RENAME_DEFAULTS, ...((this._renameOwnOpts || {})[id] || scan.options) };
        if (scan.running) this._renameStartPoll(); else this._renameStopPoll();
        if (!scan.running && scan.finished && this.renamePicksFor !== scan.started) this.renameDefaultPicks();
      } catch (e) {
        // A missed answer or two while it is followed is not the end of it.
        if (this._renamePoll && ++this._renamePollMissed < 10) return;
        this._renameStopPoll();
        this.showToast('Could not read the rename check: ' + e.message, 'error', 8000);
      }
    },

    async startRenameCheck() {
      const id = this.renameInstanceId;
      if (this.renameStarting === id) return;
      this.renameStarting = id;
      this._renameOwnOpts = { ...this._renameOwnOpts, [id]: { ...this.renameOpts } };
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/rename/scan', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(this.renameOpts),
        });
        if (!resp.ok) {
          const err = await resp.json().catch(() => ({}));
          if (id !== this.renameInstanceId) return;
          // One is going already, started elsewhere: follow it.
          if (resp.status === 409) await this.renameFetch();
          if (!(this.renameScan && this.renameScan.running)) this.showToast(err.error || 'Could not start the check', 'error', 8000);
          return;
        }
        const scan = await resp.json();
        // The check is the answer to the offer; the server cleared it too.
        this.renameOffers = { ...this.renameOffers, [id]: null };
        if (id !== this.renameInstanceId) return;
        this.renameScan = scan;
        this.renameExpanded = {};
        this._renameStartPoll();
      } catch (e) {
        this.showToast('Could not start the check: ' + e.message, 'error', 8000);
      } finally {
        if (this.renameStarting === id) this.renameStarting = false;
      }
    },

    async cancelRenameCheck() {
      await fetch('/api/instances/' + encodeURIComponent(this.renameInstanceId) + '/rename/scan/cancel', { method: 'POST' }).catch(() => {});
      await this.renameFetch();
    },

    _renameStartPoll() {
      if (this._renamePoll) return;
      this._renamePoll = setInterval(() => {
        if (!this.renameOpen) { this._renameStopPoll(); return; }
        this.renameFetch();
      }, 1000);
    },

    _renameStopPoll() {
      if (this._renamePoll) clearInterval(this._renamePoll);
      this._renamePoll = null;
    },

    // --- Item state ---

    renameItemBlocked(it) { return !!(it.folder && it.folder.blockers && it.folder.blockers.length); },
    renameItemHeld(it) {
      return !!(this.renameAllHeld(it) || (it.folder && it.folder.irregular && it.folder.irregular.length) || (it.files || []).some(f => f.holds && f.holds.length));
    },
    // Held as a whole: the folder may be another movie's or series'.
    renameAllHeld(it) { return !!(it.holds && it.holds.length); },
    renameFileHeld(f) { return !!(f.holds && f.holds.length); },

    renameCounts() {
      const s = this.renameScan;
      const c = { items: 0, files: 0, folders: 0, held: 0, blocked: 0, errors: 0 };
      if (!s) return c;
      for (const it of s.items || []) {
        if (it.error) { c.errors++; continue; }
        c.items++;
        c.files += (it.files || []).length;
        if (it.folder) c.folders++;
        if (this.renameItemHeld(it)) c.held++;
        if (this.renameItemBlocked(it)) c.blocked++;
      }
      return c;
    },

    renameFileMatches(it, f) {
      if (this.renameKind && f.kind !== this.renameKind) return false;
      if (this.renameFilter === 'held' && !this.renameAllHeld(it) && !this.renameFileHeld(f)) return false;
      return true;
    },

    renameVisibleItems() {
      const s = this.renameScan;
      if (!s) return [];
      const q = this.renameSearch.trim().toLowerCase();
      return (s.items || []).filter(it => {
        if (q && !(it.title || '').toLowerCase().includes(q)) return false;
        if (this.renameType && it.seriesType !== this.renameType) return false;
        switch (this.renameFilter) {
          case 'files': if (!(it.files || []).length) return false; break;
          case 'folders': if (!it.folder) return false; break;
          case 'held': if (!this.renameItemHeld(it)) return false; break;
          case 'blocked': if (!this.renameItemBlocked(it)) return false; break;
          case 'errors': if (!it.error) return false; break;
        }
        if (this.renameKind) return (it.files || []).some(f => f.kind === this.renameKind);
        return true;
      });
    },

    // Files of one item grouped by season (Sonarr) or as one group (Radarr).
    // The Folders filter shows the folder change only.
    renameGroups(it) {
      if (this.renameFilter === 'folders') return [];
      const files = (it.files || []).filter(f => this.renameFileMatches(it, f));
      if (this.renameScan?.appType !== 'sonarr') return [{ key: 'all', label: '', files }];
      const by = new Map();
      for (const f of files) {
        const k = f.season ?? 0;
        if (!by.has(k)) by.set(k, []);
        by.get(k).push(f);
      }
      return [...by.keys()].sort((a, b) => a - b).map(k => {
        const fs = by.get(k).slice().sort((a, b) => (a.episodes?.[0] ?? 0) - (b.episodes?.[0] ?? 0));
        return { key: 's' + k, label: k === 0 ? 'Specials' : 'Season ' + k, files: fs, kinds: [...new Set(fs.map(f => f.kind))] };
      });
    },

    renameToggle(key) {
      this.renameExpanded = { ...this.renameExpanded, [key]: !this.renameExpanded[key] };
    },

    renameKindLabel(kind) {
      return { capitals: 'Capitals only', punctuation: 'Spacing and punctuation', accents: 'Accents only', other: 'Other changes' }[kind] || kind;
    },

    // Old and new name split into the part they share and the part that
    // changes, for highlighting. Uses the file name only; a changed folder
    // is shown on its own line.
    renameDiff(oldPath, newPath) {
      const base = p => (p || '').split('/').pop();
      return this.namingDiffParts(base(oldPath), base(newPath));
    },

    renameDir(p) {
      const parts = (p || '').split('/');
      parts.pop();
      return parts.join('/');
    },

    renameProgress() {
      const s = this.renameScan;
      if (!s || !s.total) return 0;
      return Math.round((s.done / s.total) * 100);
    },

    renameFinishedText() {
      const s = this.renameScan;
      if (!s || !s.finished) return '';
      return this.fmtDateTime(s.finished);
    },
    // --- Picking what to rename ---

    // A folder can be picked when nothing blocks it.
    renameFolderPickable(it) { return !!(it.folder && !it.error && !this.renameItemBlocked(it)); },

    // Starts every item off with what is safe: folders without a reason to
    // look first, files without holds. Held ones can be ticked by hand.
    renameDefaultPicks() {
      const s = this.renameScan;
      const picks = {};
      for (const it of (s && s.items) || []) {
        if (it.error) continue;
        const held = this.renameAllHeld(it);
        const folderHeld = held || !!(it.folder && it.folder.irregular && it.folder.irregular.length);
        const p = { folder: this.renameFolderPickable(it) && !folderHeld, files: {} };
        for (const f of it.files || []) p.files[f.fileId] = !held && !this.renameFileHeld(f);
        picks['i' + it.id] = p;
      }
      this.renamePicks = picks;
      this.renamePicksFor = s ? s.started : '';
    },

    renamePickNone() { this.renamePicks = {}; },

    renamePick(it) { return this.renamePicks['i' + it.id] || { folder: false, files: {} }; },

    renameSetFolder(it, on) {
      const p = this.renamePick(it);
      this.renamePicks = { ...this.renamePicks, ['i' + it.id]: { ...p, folder: on && this.renameFolderPickable(it) } };
    },

    renameSetFile(it, f, on) {
      const p = this.renamePick(it);
      this.renamePicks = { ...this.renamePicks, ['i' + it.id]: { ...p, files: { ...p.files, [f.fileId]: on } } };
    },

    // 'all', 'some' or 'none' of the item's pickable parts are picked.
    renameItemPickState(it) {
      const p = this.renamePick(it);
      let on = 0, total = 0;
      if (this.renameFolderPickable(it)) { total++; if (p.folder) on++; }
      for (const f of it.files || []) { total++; if (p.files[f.fileId]) on++; }
      return on === 0 ? 'none' : on === total ? 'all' : 'some';
    },

    renameSetItem(it, on) {
      const files = {};
      for (const f of it.files || []) files[f.fileId] = on;
      this.renamePicks = { ...this.renamePicks, ['i' + it.id]: { folder: on && this.renameFolderPickable(it), files } };
    },

    // The picks in the form the backend takes, in the list's order.
    renameBuildPicks() {
      const out = [];
      for (const it of (this.renameScan && this.renameScan.items) || []) {
        if (it.error) continue;
        const p = this.renamePick(it);
        const pick = { id: it.id, title: it.title + (it.year ? ' (' + it.year + ')' : ''), files: [] };
        if (p.folder && this.renameFolderPickable(it)) { pick.folderFrom = it.folder.current; pick.folderTo = it.folder.expected; }
        for (const f of it.files || []) if (p.files[f.fileId]) pick.files.push({ id: f.fileId, old: f.old, new: f.new });
        if (pick.folderTo || pick.files.length) out.push(pick);
      }
      return out;
    },

    renamePickedCounts() {
      const picks = this.renameBuildPicks();
      const items = new Map(((this.renameScan && this.renameScan.items) || []).map(i => [i.id, i]));
      return {
        items: picks.length,
        folders: picks.filter(p => p.folderTo).length,
        files: picks.reduce((n, p) => n + p.files.length, 0),
        held: picks.filter(p => {
          const it = items.get(p.id);
          if (!it) return false;
          if (this.renameAllHeld(it)) return true;
          if (p.folderTo && it.folder.irregular && it.folder.irregular.length) return true;
          const held = new Set((it.files || []).filter(f => this.renameFileHeld(f)).map(f => f.fileId));
          return p.files.some(f => held.has(f.id));
        }).length,
      };
    },

    // Why the Rename button is off, or '' when it can be used.
    renameRunBlocked() {
      const s = this.renameScan;
      if (!s || s.running) return 'Run a check first';
      if (s.stale) return 'Files were renamed since this check; check again first';
      if (this.renameRun && this.renameRun.running) return 'A rename run is going';
      if (this.instanceStatus[this.renameInstanceId] !== 'connected') return 'The instance is not connected';
      const c = this.renamePickedCounts();
      if (!c.items) return 'Nothing picked';
      if (c.items > 200) return 'At most 200 items per run; pick fewer';
      return '';
    },

    // --- Rename run ---

    async renameRunFetch() {
      const id = this.renameInstanceId;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/rename/run');
        if (!resp.ok) throw new Error((await resp.json().catch(() => ({}))).error || 'HTTP ' + resp.status);
        const run = await resp.json();
        if (id !== this.renameInstanceId) return;
        this._renameRunPollMissed = 0;
        const wasRunning = !!(this.renameRun && this.renameRun.running);
        this.renameRun = run.never ? null : run;
        if (run.running) this._renameRunStartPoll();
        else {
          this._renameRunStopPoll();
          if (wasRunning) {
            const failed = run.stopped ? ' It stopped: ' + run.stopped : '';
            this.showToast('Rename run finished.' + failed, run.stopped ? 'error' : 'success', run.stopped ? 12000 : 5000);
            const opts = this.renameOpts; // may have been changed during the run
            await this.renameFetch();
            if (id === this.renameInstanceId) {
              this.renameOpts = opts;
              await this._renameRecheck();
            }
          }
        }
      } catch (e) {
        if (this._renameRunPoll && ++this._renameRunPollMissed < 10) return;
        this._renameRunStopPoll();
        this.showToast('Could not read the rename run: ' + e.message, 'error', 8000);
      }
    },

    async startRenameRun() {
      if (this.renameRunStarting || this.renameRunBlocked()) return;
      this.renameRunStarting = true;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(this.renameInstanceId) + '/rename/run', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ items: this.renameBuildPicks() }),
        });
        if (!resp.ok) {
          const err = await resp.json().catch(() => ({}));
          this.showToast(err.error || 'Could not start renaming', 'error', 10000);
          return;
        }
        this.renameRun = await resp.json();
        this.renameConfirm = false;
        if (this.renameScan) this.renameScan = { ...this.renameScan, stale: true };
        this._renameRunStartPoll();
      } finally {
        this.renameRunStarting = false;
      }
    },

    async stopRenameRun() {
      await fetch('/api/instances/' + encodeURIComponent(this.renameInstanceId) + '/rename/run/stop', { method: 'POST' }).catch(() => {});
      await this.renameRunFetch();
    },

    _renameRunStartPoll() {
      if (this._renameRunPoll) return;
      this._renameRunPoll = setInterval(() => {
        if (!this.renameOpen) { this._renameRunStopPoll(); return; }
        this.renameRunFetch();
      }, 1000);
    },

    _renameRunStopPoll() {
      if (this._renameRunPoll) clearInterval(this._renameRunPoll);
      this._renameRunPoll = null;
    },

    // Progress by folders and files, so it moves within a big series.
    renameRunProgress(run) {
      const r = run || this.renameRun;
      if (!r) return 0;
      if (r.parts) return Math.min(100, Math.round((r.partsDone / r.parts) * 100));
      return r.total ? Math.round((r.done / r.total) * 100) : 0;
    },

    renameRunStatusLabel(status) {
      return { renamed: 'Renamed', skipped: 'Partly or not renamed', failed: 'Failed', gone: 'Deleted from the Arr' }[status] || status;
    },

    // "2 folders and 26 files renamed", leaving out a part that is 0.
    renameRunSummary(c) { return this.renameCountText(c) + ' renamed'; },

    // "2 folders and 1 file", "25 files": a part that is 0 is left out.
    renameCountText(c) {
      const parts = [];
      if (c.folders) parts.push(c.folders + (c.folders === 1 ? ' folder' : ' folders'));
      if (c.files || !c.folders) parts.push(c.files + (c.files === 1 ? ' file' : ' files'));
      return parts.join(' and ');
    },

    renameRunCounts(run) {
      const r = run || this.renameRun;
      const c = { renamed: 0, skipped: 0, failed: 0, gone: 0, files: 0, folders: 0 };
      for (const it of (r && r.items) || []) {
        c[it.status] = (c[it.status] || 0) + 1;
        c.files += (it.files || []).length;
        if (it.folder) c.folders++;
      }
      return c;
    },
  },
};
