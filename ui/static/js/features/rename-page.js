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

    _renameTime(t) {
      if (!t) return '';
      const d = new Date(t), now = new Date();
      const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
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
      const when = 'Last check ' + this._renameTime(chk.finished);
      if (chk.error) return [when + ': failed', chk.error, 'err'];
      if (chk.cancelled) return [when + ': stopped', '', ''];
      if (chk.stale) return [when, 'Files were renamed since; check again to see what is left', ''];
      if (!chk.found) return [when, 'Every file is named as set' + (chk.errors ? '; ' + chk.errors + ' could not be read' : ''), chk.errors ? 'err' : ''];
      const parts = [];
      if (chk.safe) parts.push(chk.safe + ' to rename');
      if (chk.look) parts.push(chk.look + ' to look at first');
      if (chk.errors) parts.push(chk.errors + ' could not be read');
      return [when, parts.join(', '), ''];
    },

    // [main, sub]: the schedule.
    renameRowWhen(e) {
      if (e.loading) return ['', ''];
      if (!e.every) return ['Only when you start it', ''];
      return [this.renameAutoWhen(e) + ', at most ' + (e.max || 50), e.next ? 'next ' + this._renameTime(e.next) : ''];
    },

    // { text, pct } while a check or rename goes, else null.
    renameRowProgress(e) {
      const x = (e.run && e.run.running) ? e.run : (e.check && e.check.running) ? e.check : null;
      if (!x || !x.total) return null;
      return { text: x.done.toLocaleString() + ' of ' + x.total.toLocaleString(), pct: Math.min(100, Math.round(x.done * 100 / x.total)) };
    },

    // [label, action] for the row button, or null.
    renameRowAction(e, inst) {
      if (e.loading) return null;
      if ((e.run && e.run.running) || (e.check && e.check.running)) return ['Open', () => this.openRenameCheckFor(inst.id)];
      if (this.instanceStatus[inst.id] === 'failed') return null;
      return ['Check files', () => this.openRenameCheckFor(inst.id, true)];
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
