// Rename page under Media Management: every instance of the app as a card
// folded to one line, with its automatic rename and the latest check or run.
// The open card holds the automatic rename settings; Check files opens the
// check window (rename.js) for that instance.

// The summary read in flight per app, outside Alpine's reactive state.
const renameSummaryReads = {};

export default {
  state: {
    renameSummary: { radarr: null, sonarr: null },
    renameOpenCard: { radarr: '', sonarr: '' },
    // The latest Check all or Rename all per app, as the server has it.
    renameAllJob: { radarr: null, sonarr: null },
    renameAllConfirm: false,
    // Instance id -> ticked in the Rename all confirm.
    renameAllTick: {},
    // What Rename all renames: '' (folders and files), files, folders, tba.
    renameAllWhat: '',
    // Instance id -> start of the check the open confirm showed.
    renameAllSeen: {},
    renameAllBusy: false,
  },
  methods: {
    renameOnPage() {
      return this.currentSection === 'media-management' && this.getMediaTab(this.activeAppType) === 'rename';
    },

    renamePageEnter(app) {
      // Outside the page's x-effect: what this reads and sets must not make
      // the effect run again.
      queueMicrotask(() => this._renamePageEnter(app));
    },

    _renamePageEnter(app) {
      if (!this.renameOnPage() || this.activeAppType !== app) return;
      this.loadRenameSummary(app);
      this.loadRenameAll(app);
      const list = this.instancesOfType(app);
      let open = this.renameOpenCard[app];
      if (!open) {
        try { open = localStorage.getItem('clonarr-rename-open-' + app) || ''; } catch (e) { open = ''; }
        if (!open && list.length === 1) open = list[0].id;
      }
      if (open && !list.some(i => i.id === open)) open = '';
      if (open !== this.renameOpenCard[app]) this.renameOpenCard = { ...this.renameOpenCard, [app]: open };
      if (open) this._renameShow(app, open);
    },

    _renameShow(app, id) {
      if (this.mediaInstanceId[app] !== id) this.selectMediaInstance(app, id);
      if (this.renameAutoFor !== id) return this.loadRenameAuto(id);
      return Promise.resolve();
    },

    _renameRemember(app, id) {
      this.renameOpenCard = { ...this.renameOpenCard, [app]: id };
      try { localStorage.setItem('clonarr-rename-open-' + app, id); } catch (e) { /* no storage */ }
    },

    // Opens a card, or folds the open one. Opening another while the open
    // one has unsaved changes asks first.
    renameToggleCard(inst) {
      const app = this.activeAppType;
      if (this.renameOpenCard[app] === inst.id) { this._renameRemember(app, ''); return Promise.resolve(false); }
      const go = () => {
        this._renameRemember(app, inst.id);
        return this._renameShow(app, inst.id).then(() => true);
      };
      if (this.renameAutoFor && this.renameAutoFor !== inst.id && this.renameAutoDirty()) {
        const name = (this.instances.find(i => i.id === this.renameAutoFor) || {}).name || 'the open instance';
        return new Promise(resolve => {
          this.confirmModal = {
            show: true, title: 'Unsaved changes',
            message: 'The automatic rename of ' + name + ' has changes that are not saved. Open ' + inst.name + ' and leave them?',
            confirmLabel: 'Leave them', cancelLabel: 'Stay',
            onConfirm: () => { this.renameAutoForm = this._renameAutoFormOf(this.renameAuto); this.renameAutoFor = ''; go().then(resolve); },
            onCancel: () => resolve(false),
          };
        });
      }
      return go();
    },

    async loadRenameSummary(app) {
      app = app || this.activeAppType;
      const busy = renameSummaryReads;
      if (busy[app]) return busy[app];
      busy[app] = (async () => {
        try {
          const resp = await fetch('/api/rename/summary?type=' + encodeURIComponent(app));
          if (resp.ok) this.renameSummary = { ...this.renameSummary, [app]: (await resp.json()) || [] };
        } catch (e) { /* next poll */ } finally { busy[app] = null; }
      })();
      return busy[app];
    },

    // The 5 s poll while the tab shows: the summary, and the open card's
    // setting again if reading it failed.
    renamePagePoll() {
      this.loadRenameSummary();
      this.loadRenameAll();
      const id = this.renameOpenCard[this.activeAppType];
      if (id && this.renameAutoFor !== id) this._renameShow(this.activeAppType, id);
    },

    // The instance's line, or a stand-in until the summary is read.
    renameSum(id) {
      const list = this.renameSummary[this.activeAppType];
      return (list && list.find(e => e.instanceId === id)) || { instanceId: id, loading: !list };
    },

    renameBarText() {
      const list = this.instancesOfType(this.activeAppType);
      const sums = list.map(i => this.renameSum(i.id));
      const auto = sums.filter(e => e.every).length;
      const busy = sums.filter(e => (e.run && e.run.running) || (e.check && e.check.running)).length;
      let t = list.length + (list.length === 1 ? ' instance' : ' instances');
      if (auto) t += ' · ' + auto + ' renaming automatically';
      if (busy) t += ' · ' + busy + ' checking or renaming now';
      return t;
    },

    // --- Check all and Rename all ---

    async loadRenameAll(app) {
      app = app || this.activeAppType;
      try {
        const resp = await fetch('/api/rename/all?type=' + encodeURIComponent(app));
        if (!resp.ok) return;
        const job = await resp.json();
        const prev = this.renameAllJob[app];
        this.renameAllJob = { ...this.renameAllJob, [app]: job };
        // Seen ending here: say how it went.
        if (prev && prev.running && job && !job.running && prev.started === job.started) this._renameAllEnded(job);
      } catch (e) { /* next poll */ }
    },

    _renameAllEnded(job) {
      const name = id => (this.instances.find(i => i.id === id) || {}).name || id;
      const what = job.kind === 'check' ? 'Check all' : 'Rename all';
      let msg = what + (job.stopped ? ' stopped' : ' is done') + ': ' + job.done.length + ' of ' + job.ids.length + ' instances.';
      if (job.skipped.length) msg += ' Left out: ' + job.skipped.map(x => name(x.instanceId) + ' (' + x.why + ')').join(', ') + '.';
      this.showToast(msg, job.skipped.length || job.stopped ? 'error' : 'success', 9000);
      this.loadRenameSummary(job.appType);
    },

    renameAllGoing() {
      const job = this.renameAllJob[this.activeAppType];
      return !!(job && job.running);
    },

    // The bar's line while Check all or Rename all goes.
    renameAllText() {
      const job = this.renameAllJob[this.activeAppType];
      if (!job || !job.running) return '';
      const inst = this.instances.find(i => i.id === job.current);
      const n = job.done.length + job.skipped.length + (job.current ? 1 : 0);
      return (job.kind === 'check' ? 'Checking ' : 'Renaming ') + (inst ? inst.name : '…') + ' (' + n + ' of ' + job.ids.length + ')';
    },

    renameCheckAll() {
      const app = this.activeAppType;
      const n = this.instancesOfType(app).length;
      const arr = app === 'sonarr' ? 'Sonarr' : 'Radarr';
      this.confirmModal = {
        show: true, title: 'Check all ' + n + ' instances?',
        message: 'Checks the files of each ' + arr + ' instance, one after the other. Nothing is renamed. '
          + 'Each check takes the place of the last one on that instance, also one open in Check files.',
        confirmLabel: 'Check all', cancelLabel: 'Cancel',
        onConfirm: () => this._renameAllPost('check', { type: app }),
        onCancel: () => {},
      };
    },

    async _renameAllPost(kind, body) {
      const app = body.type;
      this.renameAllBusy = true;
      try {
        const resp = await fetch('/api/rename/all/' + kind, {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
        });
        const out = await resp.json().catch(() => ({}));
        if (!resp.ok) { this.showToast(out.error || 'Could not start it', 'error', 8000); return false; }
        this.renameAllJob = { ...this.renameAllJob, [app]: out };
        this.loadRenameSummary(app);
        return true;
      } catch (e) {
        this.showToast('Could not start it: ' + e.message, 'error', 8000);
        return false;
      } finally { this.renameAllBusy = false; }
    },

    async renameStopAll() {
      try {
        await fetch('/api/rename/all/stop', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ type: this.activeAppType }) });
      } catch (e) { /* the poll shows it */ }
      this.loadRenameAll();
    },

    // What Rename all would do per instance, from each one's latest check:
    // go [{inst, n, look, at}] and skip [{inst, why}].
    renameAllPlan() {
      const go = [], skip = [];
      for (const inst of this.instancesOfType(this.activeAppType)) {
        const e = this.renameSum(inst.id), c = e.check;
        let why = '';
        if (e.loading) why = 'reading…';
        else if (!c || (!c.running && !c.finished)) why = 'not checked yet';
        else if (c.running) why = 'checking now';
        else if (e.run && e.run.running) why = 'renaming now';
        else if (e.autoGoing) why = 'its automatic rename is going on';
        else if (c.error || c.cancelled) why = 'its last check did not finish';
        else if (c.stale) why = 'renamed since its last check; check again';
        else if (!this._renameAllCount(c).rename) why = this._renameAllCount(c).look ? 'only items to look at first' : 'nothing to rename';
        else if (this.instanceStatus[inst.id] === 'failed') why = 'not reachable';
        else if (this.renameAllConfirm && this.renameAllSeen[inst.id] !== c.started) why = 'checked again since this opened; open Rename all again';
        if (why) skip.push({ inst, why });
        else go.push({ inst, n: this._renameAllCount(c).rename, check: c, at: c.finished, started: c.started });
      }
      return { go, skip };
    },

    // One instance's line in the Rename all confirm. An item with something
    // to look at first can still have safe files: those are renamed, the
    // rest of it stays.
    // A check's counts for the chosen what to rename.
    _renameAllCount(c) {
      const by = c.by && c.by[this.renameAllWhat];
      return by || (this.renameAllWhat ? { rename: 0, files: 0, folders: 0, look: 0 } : { rename: c.rename || 0, files: c.files || 0, folders: c.folders || 0, look: c.look || 0 });
    },

    renameAllLine(x) {
      let t;
      if (!this.renameAllWhat) t = this.renameCheckText(x.check);
      else {
        const k = this._renameAllCount(x.check);
        t = this._renameItems(k.rename) + ' to rename (' + this.renameCountText(k) + ')'
          + (k.look ? ', ' + this._renameItems(k.look) + ' to look at first' : '');
      }
      return t + ' · checked ' + this._renameTime(x.at);
    },

    // A new choice of what to rename ticks every instance that has some.
    renameAllSetWhat(what) {
      this.renameAllWhat = what;
      const tick = {};
      for (const x of this.renameAllPlan().go) tick[x.inst.id] = true;
      this.renameAllTick = tick;
    },

    // What a finished check found, counted as Rename all and an automatic
    // run would rename it: an item with something to look at first can
    // still have safe files, renamed while the rest of it stays. Items are
    // series or movies; the files and folders in them follow in brackets.
    renameCheckText(c) {
      const parts = [];
      const part = Math.max(0, (c.rename || 0) - (c.safe || 0));
      if (c.rename) {
        const inner = [this.renameCountText(c)];
        if (part) inner.push(part + ' only in part');
        parts.push(this._renameItems(c.rename) + ' to rename (' + inner.join('; ') + ')');
      }
      if (c.look) parts.push(this._renameItems(c.look) + ' to look at first');
      if (c.errors) parts.push(c.errors + ' could not be read');
      return parts.join(', ');
    },

    // "11 series", "1 movie".
    _renameItems(n) {
      if (this.activeAppType === 'sonarr') return n + ' series';
      return n + (n === 1 ? ' movie' : ' movies');
    },

    renameAllTicked() {
      return this.renameAllPlan().go.filter(x => this.renameAllTick[x.inst.id]);
    },

    async renameOpenAll() {
      await this.loadRenameSummary();
      if (this.renameAllWhat === 'tba' && this.activeAppType !== 'sonarr') this.renameAllWhat = '';
      const tick = {}, seen = {};
      for (const inst of this.instancesOfType(this.activeAppType)) {
        const c = this.renameSum(inst.id).check;
        if (c && c.finished && !c.running) seen[inst.id] = c.started;
      }
      for (const x of this.renameAllPlan().go) tick[x.inst.id] = true;
      this.renameAllTick = tick;
      this.renameAllSeen = seen;
      this.renameAllConfirm = true;
    },

    async renameStartAll() {
      const go = this.renameAllTicked();
      if (!go.length || this.renameAllBusy) return;
      // The checks shown here: one started since is left alone. started is
      // sent back as the server wrote it; through Date it would lose its
      // nanoseconds and match no check.
      const checks = {};
      for (const x of go) checks[x.inst.id] = x.started;
      const ok = await this._renameAllPost('rename', { type: this.activeAppType, ids: go.map(x => x.inst.id), checks, what: this.renameAllWhat });
      if (ok) this.renameAllConfirm = false;
    },

    _renameTime(t) {
      if (!t) return '';
      const d = new Date(t), now = new Date();
      const time = this.fmtTime(d, { hour: '2-digit', minute: '2-digit' });
      if (d.toDateString() === now.toDateString()) return time;
      return d.toLocaleDateString([], { day: 'numeric', month: 'short' }) + ' ' + time;
    },

    // [label, class] for the state pill.
    renameRowPill(e) {
      if (e.loading) return ['…', 'off'];
      if (this.instanceStatus[e.instanceId] === 'failed') return ['Not reachable', 'bad'];
      if (e.run && e.run.running) return ['Renaming', 'busy'];
      if (e.check && e.check.running) return ['Checking', 'busy'];
      if (e.every) return ['Automatic', 'on'];
      return ['Off', 'off'];
    },

    // [main, sub, kind]: what is going on, or the latest outcome. kind is
    // 'err' for a failure and 'offer' for a naming change to check.
    renameRowNow(e) {
      if (e.loading) return ['', '', ''];
      if (e.error) return ['Could not read: ' + e.error, '', 'err'];
      const run = e.run, chk = e.check, last = e.last;
      if (run && run.running) return ['Renaming ' + run.done + ' of ' + run.total, run.current || '', ''];
      if (chk && chk.running) return ['Checking ' + (chk.total ? chk.done + ' of ' + chk.total : 'the library'), e.autoGoing ? 'automatic run' : '', ''];
      if (e.offer && (e.offer.formats || []).length) {
        const f = e.offer.formats;
        return ['The naming changed ' + new Date(e.offer.since).toLocaleDateString() + ': check the files',
          f.length > 2 ? f.length + ' naming formats' : f.join(' and '), 'offer'];
      }
      const ts = x => (x && x.finished ? new Date(x.finished).getTime() : 0);
      const newest = Math.max(ts(last), ts(run), ts(chk));
      if (!newest) return ['No check since clonarr started', '', ''];
      if (last && ts(last) === newest) {
        const when = 'Last automatic run ' + this._renameTime(last.finished);
        if (last.error) return [when + ': failed', last.error, 'err'];
        const parts = [last.renamed + ' renamed'];
        if (last.failed) parts.push(last.failed + ' failed');
        if (last.look) parts.push(last.look + ' to look at first');
        if (last.later) parts.push(last.later + ' wait for the next run');
        return [when, parts.join(', ') + (last.stopped ? '. Stopped: ' + last.stopped : ''), last.failed || last.stopped ? 'err' : ''];
      }
      if (run && ts(run) === newest) {
        const parts = [run.renamed + ' of ' + run.total + ' renamed'];
        if (run.failed) parts.push(run.failed + ' failed');
        return ['Renamed ' + this._renameTime(run.finished), parts.join(', ') + (run.stopped ? '. Stopped: ' + run.stopped : ''),
          run.failed || run.stopped ? 'err' : ''];
      }
      const when = 'Last check ' + this._renameTime(chk.finished) + (chk.titleFilter ? ', titles containing "' + chk.titleFilter + '"' : '') + this.renameIgnoreNote(chk);
      if (chk.error) return [when + ': failed', chk.error, 'err'];
      if (chk.cancelled) return [when + ': stopped', '', ''];
      if (chk.stale) return [when, 'Files were renamed since; check again to see what is left', ''];
      if (!chk.found) return [when, 'Every file is named as set' + (chk.errors ? '; ' + chk.errors + ' could not be read' : ''), chk.errors ? 'err' : ''];
      return [when, this.renameCheckText(chk), ''];
    },

    // [main, sub]: the schedule.
    renameRowWhen(e) {
      if (e.loading) return ['', ''];
      if (!e.every) return ['Only when you start it', ''];
      const sub = [e.next ? 'next ' + this._renameTime(e.next) : '', e.titleFilter ? 'titles containing "' + e.titleFilter + '"' : '', this.renameIgnoreNote(e).slice(2)].filter(Boolean).join(' · ');
      return [this.renameAutoWhen(e) + (e.whole ? ', whole library, ' + (e.max || 50) + ' at a time' : ', at most ' + (e.max || 50)) + this.renameWhatNote(e.what), sub];
    },

    // { text, pct } while a check or rename goes, else null.
    renameRowProgress(e) {
      const x = (e.run && e.run.running) ? e.run : (e.check && e.check.running) ? e.check : null;
      if (!x || !x.total) return null;
      // An automatic run in batches: the whole run, not just this batch.
      const b = e.autoBatch;
      if (b && x === e.run && b.total) {
        const done = b.done + x.done;
        return { text: done.toLocaleString() + ' of ' + b.total.toLocaleString() + ', batch ' + b.batch + ' of ' + b.of, pct: Math.min(100, Math.round(done * 100 / b.total)) };
      }
      return { text: x.done.toLocaleString() + ' of ' + x.total.toLocaleString(), pct: Math.min(100, Math.round(x.done * 100 / x.total)) };
    },

    // [label, action] for the row button, or null.
    renameRowAction(e, inst) {
      if (e.loading) return null;
      if ((e.run && e.run.running) || (e.check && e.check.running)) return ['Open', () => this.openRenameCheckFor(inst.id)];
      // A finished check with something in it (from Check all or an
      // earlier Check files) opens as it is; the list has Check again.
      if (this._renameShowable(e)) return ['Show', () => this.openRenameCheckFor(inst.id)];
      if (this.instanceStatus[inst.id] === 'failed') return null;
      return ['Check files', () => this.openRenameCheckFor(inst.id, true)];
    },

    // The latest thing on the row is a check that found something and is
    // still current.
    _renameShowable(e) {
      // A naming change asks for a new check, so the old list is not shown.
      const chk = e.check;
      if (e.error || (e.offer && (e.offer.formats || []).length)) return false;
      if (!chk || chk.running || chk.error || chk.cancelled || chk.stale || !chk.found) return false;
      const ts = x => (x && x.finished ? new Date(x.finished).getTime() : 0);
      return ts(chk) > ts(e.last) && ts(chk) >= ts(e.run);
    },

    // Find for the automatic rename title filter of the open card.
    renameFindTitle(inst) {
      this.openTitleFind(inst, this.renameAutoForm.titleFilter, text => {
        if (this.renameAutoFor === inst.id) this.renameAutoForm = { ...this.renameAutoForm, titleFilter: text };
      });
    },

    async renamePageSave(id) {
      await this.saveRenameAuto(id);
      this.loadRenameSummary();
    },

    async renamePageDismissOffer(id) {
      await this.dismissRenameOffer(id);
      this.loadRenameSummary();
    },

    // From the Naming page or the Overview: the Rename tab with this
    // instance's card open.
    goRenamePage(app, id) {
      if (id) { this.selectMediaInstance(app, id); this._renameRemember(app, id); }
      location.hash = this.navHref('media-management', { mediaTab: 'rename' });
    },
  },
};
