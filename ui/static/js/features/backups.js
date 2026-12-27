// Backup & Restore: backups of each Radarr or Sonarr instance, and of
// clonarr itself, kept on disk.
export default {
  state: {
    backupsList: { radarr: null, sonarr: null, clonarr: null },
    backupsError: { radarr: '', sonarr: '', clonarr: '' },
    backupsBusy: {},
    backupsOpen: { radarr: '', sonarr: '', clonarr: '' },
    // Restore from a backup (the restore window).
    rb: { show: false },
    // Restore of clonarr (its own window).
    rc: { show: false },
    // The shared schedule: what the server has, and the form being edited.
    bkSched: null,
    bkForm: null,
    bkSaving: false,
  },
  methods: {
    async loadBackups(app) {
      app = app || this.activeAppType;
      try {
        const resp = await fetch('/api/backups?type=' + encodeURIComponent(app));
        const data = await resp.json().catch(() => null);
        if (!resp.ok) throw new Error((data && data.error) || resp.statusText);
        this.backupsList = { ...this.backupsList, [app]: data || [] };
        this.backupsError = { ...this.backupsError, [app]: '' };
      } catch (e) {
        this.backupsError = { ...this.backupsError, [app]: e.message };
      }
    },
    // The backups of an instance, newest first.
    backupsOf(id) {
      return (this.backupsList[this.activeAppType] || []).filter(b => b.target.instanceId === id);
    },
    // Backups of this app that are of no instance here: older downloads,
    // files from another install, or of an instance since removed.
    backupsOther() {
      const ids = new Set(this.instancesOfType(this.activeAppType).map(i => i.id));
      return (this.backupsList[this.activeAppType] || []).filter(b => !ids.has(b.target.instanceId));
    },
    backupWhat(b) {
      const s = b.summary || {};
      const n = (k, one, many) => (s[k] || 0) + ' ' + ((s[k] || 0) === 1 ? one : many);
      if (b.target && b.target.type === 'clonarr') {
        if (b.schemaVersion < 2) return 'settings, ' + n('instances', 'instance', 'instances') + ', ' + n('syncRules', 'sync rule', 'sync rules');
        return [n('instances', 'instance', 'instances'), n('syncRules', 'sync rule', 'sync rules'), n('profiles', 'imported profile', 'imported profiles'), n('customFormats', 'own format', 'own formats')].join(', ');
      }
      const parts = [s.profiles + ' ' + (s.profiles === 1 ? 'profile' : 'profiles'), s.customFormats + ' ' + (s.customFormats === 1 ? 'format' : 'formats')];
      if (s.naming) parts.push('naming');
      if (s.qualitySizes) parts.push('quality sizes');
      if (s.syncRules) parts.push(s.syncRules + ' sync ' + (s.syncRules === 1 ? 'rule' : 'rules'));
      return parts.join(', ');
    },
    backupKindText(b) {
      if (b.target && b.target.type === 'clonarr' && b.schemaVersion < 2) return 'Settings only (earlier copy)';
      if (b.schemaVersion < 2) return 'Older download';
      return { manual: 'By hand', scheduled: 'Scheduled', automatic: 'Automatic', 'before-restore': 'Before a restore' }[b.kind] || '';
    },
    backupRowLast(inst) {
      if (!this.backupsList[this.activeAppType]) return ['Reading…', ''];
      const b = this.backupsOf(inst.id)[0];
      if (!b) return ['No backup yet', ''];
      return ['Last backup ' + this.fmtDateTime(b.createdAt, { dateStyle: 'medium', timeStyle: 'short' }), this.backupWhat(b)];
    },
    backupToggle(inst) {
      const app = this.activeAppType;
      this.backupsOpen = { ...this.backupsOpen, [app]: this.backupsOpen[app] === inst.id ? '' : inst.id };
    },
    async backupNow(inst) {
      if (this.backupsBusy[inst.id]) return;
      this.backupsBusy = { ...this.backupsBusy, [inst.id]: true };
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(inst.id) + '/backups', { method: 'POST' });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        this.showToast('Backup of ' + inst.name + ' saved: ' + this.backupWhat(data) + '.', 'info', 5000);
        await this.loadBackups(inst.type);
      } catch (e) {
        this.showToast(e.message, 'error', 10000);
      } finally {
        this.backupsBusy = { ...this.backupsBusy, [inst.id]: false };
      }
    },
    async backupDownload(b) {
      if (b.target && b.target.type === 'clonarr') {
        const ok = await new Promise(resolve => {
          this.confirmModal = {
            show: true, title: 'Download a backup of clonarr',
            message: 'This file holds the API keys of your Radarr and Sonarr instances, and any passwords and notification links saved in clonarr. Keep it somewhere safe and do not share it.',
            confirmLabel: 'Download', onConfirm: () => resolve(true), onCancel: () => resolve(false),
          };
        });
        if (!ok) return;
      }
      try {
        const resp = await fetch('/api/backups/file?path=' + encodeURIComponent(b.path));
        if (!resp.ok) {
          const data = await resp.json().catch(() => ({}));
          throw new Error(data.error || resp.statusText);
        }
        const blob = await resp.blob();
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = b.path.split('/').pop();
        document.body.appendChild(a);
        a.click();
        a.remove();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
      } catch (e) {
        this.showToast('Could not download the backup: ' + e.message, 'error', 8000);
      }
    },
    async backupDelete(b) {
      const when = this.fmtDateTime(b.createdAt, { dateStyle: 'medium', timeStyle: 'short' });
      const ok = await new Promise(resolve => {
        this.confirmModal = {
          show: true, title: 'Delete backup',
          message: 'Delete the backup of ' + (b.target.type === 'clonarr' ? 'clonarr' : (b.target.instanceName || 'this instance')) + ' from ' + when + ' (' + this.backupWhat(b) + ')? The file is removed from the backups folder.',
          confirmLabel: 'Delete', onConfirm: () => resolve(true), onCancel: () => resolve(false),
        };
      });
      if (!ok) return;
      try {
        const resp = await fetch('/api/backups/file?path=' + encodeURIComponent(b.path), { method: 'DELETE' });
        if (!resp.ok) {
          const data = await resp.json().catch(() => ({}));
          throw new Error(data.error || resp.statusText);
        }
        await this.loadBackups(b.target.type);
      } catch (e) {
        this.showToast('Could not delete the backup: ' + e.message, 'error', 8000);
      }
    },

    // ---- The schedule ----
    async loadBackupSchedule() {
      try {
        const resp = await fetch('/api/backups/schedule');
        const data = await resp.json().catch(() => null);
        if (!resp.ok) throw new Error((data && data.error) || resp.statusText);
        this.bkApplySchedule(data);
      } catch (e) {
        this.backupsError = { ...this.backupsError, clonarr: 'the schedule: ' + e.message };
      }
    },
    bkApplySchedule(data) {
      // Keep edits in progress when a reload comes in.
      const dirty = this.bkForm && this.bkDirty();
      this.bkSched = data;
      if (!dirty) this.bkForm = { auto: data.settings.auto, everyHours: data.settings.everyHours, startAt: data.settings.startAt || '', keep: data.settings.keep };
    },
    bkDirty() {
      if (!this.bkSched || !this.bkForm) return false;
      const a = this.bkSched.settings, f = this.bkForm;
      return a.auto !== f.auto || Number(a.everyHours) !== Number(f.everyHours) || (a.startAt || '') !== (f.startAt || '') || Number(a.keep) !== Number(f.keep);
    },
    async bkSave(off) {
      if (this.bkSaving || !this.bkSched) return;
      const f = this.bkForm;
      const body = {
        auto: !!f.auto, everyHours: parseInt(f.everyHours, 10) || 0, startAt: f.startAt || '', keep: parseInt(f.keep, 10) || 0,
        off: off || this.bkSched.settings.off || {},
      };
      // A toggle on a row saves only that, with the settings as saved.
      if (off) Object.assign(body, { auto: this.bkSched.settings.auto, everyHours: this.bkSched.settings.everyHours, startAt: this.bkSched.settings.startAt || '', keep: this.bkSched.settings.keep });
      this.bkSaving = true;
      try {
        const resp = await fetch('/api/backups/schedule', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        const keepForm = off && this.bkDirty() ? { ...this.bkForm } : null;
        this.bkSched = data;
        this.bkForm = keepForm || { auto: data.settings.auto, everyHours: data.settings.everyHours, startAt: data.settings.startAt || '', keep: data.settings.keep };
        if (!off) this.showToast('Backup schedule saved.', 'info', 4000);
      } catch (e) {
        // Redraw from what is saved, so a row's box goes back.
        this.bkSched = { ...this.bkSched };
        this.showToast('Could not save the backup schedule: ' + e.message, 'error', 8000);
      } finally {
        this.bkSaving = false;
      }
    },
    bkNextText() {
      const s = this.bkSched;
      if (!s) return '';
      if (!s.settings.auto) return 'Scheduled backups are off.';
      return s.next ? 'Next backup ' + this.fmtDateTime(s.next, { dateStyle: 'medium', timeStyle: 'short' }) + '.' : 'The first backup is planned within a minute.';
    },
    backupScheduled(inst) {
      return !!(this.bkSched && !(this.bkSched.settings.off || {})[inst.id]);
    },
    backupSetScheduled(inst, on) {
      const off = { ...((this.bkSched && this.bkSched.settings.off) || {}) };
      if (on) delete off[inst.id]; else off[inst.id] = true;
      return this.bkSave(off);
    },
    // How the schedule last went for an instance: [text, is an error].
    backupSchedLine(inst) {
      const s = this.bkSched;
      if (!s || !s.settings.auto) return ['', false];
      if (!this.backupScheduled(inst)) return ['Not in the schedule', false];
      const row = (s.rows || {})[inst.id];
      if (!row || !row.lastCheck) return ['Scheduled', false];
      const when = this.fmtDateTime(row.lastCheck, { dateStyle: 'medium', timeStyle: 'short' });
      if (row.lastError) return ['Scheduled backup failed ' + when + ': ' + row.lastError, true];
      return [row.lastUnchanged ? 'Checked ' + when + ', no changes since the last backup' : 'Scheduled backup saved ' + when, false];
    },

    // ---- clonarr's own backups ----
    clonarrBackupLast() {
      const list = this.backupsList.clonarr;
      if (!list) return ['Reading…', ''];
      if (!list.length) return ['No backup yet', ''];
      return ['Last backup ' + this.fmtDateTime(list[0].createdAt, { dateStyle: 'medium', timeStyle: 'short' }), this.backupWhat(list[0])];
    },
    async clonarrBackupNow() {
      if (this.backupsBusy.clonarr) return;
      this.backupsBusy = { ...this.backupsBusy, clonarr: true };
      try {
        const resp = await fetch('/api/clonarr/backups', { method: 'POST' });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        this.showToast('Backup of clonarr saved: ' + this.backupWhat(data) + '.', 'info', 5000);
        await this.loadBackups('clonarr');
      } catch (e) {
        this.showToast(e.message, 'error', 10000);
      } finally {
        this.backupsBusy = { ...this.backupsBusy, clonarr: false };
      }
    },
    rcOpen() {
      this.rc = { show: true, step: 'pick', busy: false, error: '', source: null, info: null, preview: null, pick: {}, more: {}, result: null };
      if (!this.backupsList.clonarr) this.loadBackups('clonarr');
    },
    rcClose() {
      this.rc = { show: false };
      this.loadBackups('clonarr');
    },
    rcChoose(b) {
      this.rc.source = { path: b.path };
      return this.rcLoadPreview();
    },
    async rcUpload(event) {
      const file = event.target.files?.[0];
      event.target.value = '';
      if (!file) return;
      try {
        const data = JSON.parse(await file.text());
        if (!data || typeof data !== 'object') throw new SyntaxError();
        this.rc.source = { backup: data };
      } catch (e) {
        this.rc.error = 'That file is not a backup of clonarr.';
        return;
      }
      return this.rcLoadPreview();
    },
    async rcLoadPreview() {
      const rc = this.rc;
      rc.busy = true;
      rc.error = '';
      try {
        const resp = await fetch('/api/clonarr/restore/preview', {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(rc.source),
        });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        if (this.rc !== rc) return;
        rc.info = data.backup;
        rc.preview = data.preview;
        const pick = {};
        for (const st of data.preview.stores) pick[st.store] = st.inBackup && st.changes;
        rc.pick = pick;
        rc.more = {};
        rc.step = 'preview';
      } catch (e) {
        rc.error = 'Could not compare the backup with clonarr now: ' + e.message;
      } finally {
        rc.busy = false;
      }
    },
    // The parts as the restore would do them: library settings follow the
    // instances clonarr will have, which depends on the config part.
    rcStores() {
      const p = this.rc.preview;
      if (!p) return [];
      return p.stores.map(st => st.store === 'library' && !this.rc.pick.config && p.libraryAlone ? p.libraryAlone : st);
    },
    // A backup's date, or "an unknown date" for a plain copy of
    // clonarr.json uploaded from the browser.
    rcWhen(info) {
      const t = info && info.createdAt ? new Date(info.createdAt) : null;
      return t && t.getFullYear() > 2000 ? this.fmtDateTime(info.createdAt, { dateStyle: 'medium', timeStyle: 'short' }) : 'an unknown date';
    },
    rcStoreName(store) {
      return {
        config: 'Settings, instances and sync rules', custom: 'Own custom formats and groups', profiles: 'Imported profiles',
        library: 'Upgrade Search and rename settings', sandbox: 'Scoring Sandbox',
      }[store] || store;
    },
    rcStoreHelp(store) {
      return {
        config: 'clonarr.json: instances with their API keys, sync rules and their history, quality sizes, naming auto-sync, notifications and every setting.',
        custom: 'Custom formats and custom format groups you made or imported in clonarr.',
        profiles: 'Profiles imported from a file or an instance, and those built in the Profile Builder.',
        library: 'Upgrade Search settings and schedules, automatic rename and the Overview cards. Progress of a search under way is not in backups.',
        sandbox: 'The releases and score sets saved in the Scoring Sandbox.',
      }[store] || '';
    },
    rcStatus(st) {
      if (!st.inBackup) return ['Not in this backup', 'same'];
      return st.changes ? ['Differs', 'changed'] : ['Same as now', 'same'];
    },
    // The changes of one part, as groups of named lines.
    rcGroups(st) {
      const g = [];
      const add = (title, list, cls) => { if (list && list.length) g.push({ title, list, cls: cls || '' }); };
      if (st.store === 'config') {
        add('Instances added', st.instances.added);
        add('Instances removed', st.instances.removed, 'rb-warn-text');
        add('Instances changed (address, API key or name)', st.instances.changed);
        add('Sync rules added', st.rules.added);
        add('Sync rules removed', st.rules.removed, 'rb-warn-text');
        add('Sync rules changed', st.rules.changed);
        add('Settings that differ', st.settings);
        add('Sync rules whose profile was gone in the Arr when the backup was taken', st.orphanedRules);
      } else {
        add('Added', st.items.added);
        add('Removed', st.items.removed, 'rb-warn-text');
        add('Changed', st.items.changed);
      }
      return g;
    },
    rcChosen() {
      return Object.keys(this.rc.pick || {}).filter(k => this.rc.pick[k]);
    },
    // A rule restored without the profiles or formats it uses.
    rcNeedsWith() {
      const pk = this.rc.pick;
      if (!pk.config || !this.rc.preview) return false;
      return this.rcStores().some(st => (st.store === 'profiles' || st.store === 'custom') && st.inBackup && st.changes && !pk[st.store]);
    },
    async rcApply() {
      const rc = this.rc;
      const stores = this.rcChosen();
      const names = stores.map(st => this.rcStoreName(st));
      const lines = ['This replaces ' + names.join(', ') + ' with the backup from ' + this.rcWhen(rc.info) + '.'];
      if (rc.pick.config) lines.push('Instances and sync rules not in the backup are removed from clonarr; nothing is removed from Radarr or Sonarr.');
      lines.push('clonarr first saves a backup of itself as it is now, so you can undo this.');
      const ok = await new Promise(resolve => {
        this.confirmModal = {
          show: true, title: 'Restore clonarr',
          message: lines.join(' '), confirmLabel: 'Restore clonarr', onConfirm: () => resolve(true), onCancel: () => resolve(false),
        };
      });
      if (!ok || this.rc !== rc) return;
      rc.busy = true;
      rc.error = '';
      try {
        const resp = await fetch('/api/clonarr/restore/apply', {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ...rc.source, stores }),
        });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        rc.result = { done: data.done || [], errors: data.errors || [], safety: data.safety || null };
        rc.step = 'done';
      } catch (e) {
        rc.error = e instanceof TypeError
          ? 'The connection to clonarr was lost before the restore answered. It may still have run: check the backups of clonarr for one marked Before a restore before you try again.'
          : e.message;
      } finally {
        rc.busy = false;
      }
    },

    // ---- Restore ----
    rbFresh(inst) {
      return { show: true, inst, step: 'pick', busy: false, error: '', source: null, info: null, preview: null,
        pick: { formats: {}, profiles: {}, modes: {}, naming: false, sizes: false, remove: {} },
        more: {}, showSame: false, showRemove: false, result: null };
    },
    openRestore(inst) {
      this.rb = this.rbFresh(inst);
      if (!this.backupsList[inst.type]) this.loadBackups(inst.type);
    },
    rbClose() {
      const done = this.rb.step === 'done';
      this.rb = { show: false };
      if (done) this.loadBackups(this.activeAppType);
    },
    // Backups of this app, this instance's first, newest first in each.
    rbBackups() {
      const inst = this.rb.inst;
      if (!inst) return [];
      const all = this.backupsList[inst.type] || [];
      return [...all.filter(b => b.target.instanceId === inst.id), ...all.filter(b => b.target.instanceId !== inst.id)];
    },
    rbChoose(b) {
      this.rb.source = { path: b.path };
      return this.rbLoadPreview();
    },
    async rbUpload(event) {
      const file = event.target.files?.[0];
      event.target.value = '';
      if (!file) return;
      try {
        const data = JSON.parse(await file.text());
        if (!data || !data._clonarrBackup) throw new Error('That file is not a clonarr backup.');
        this.rb.source = { backup: data };
      } catch (e) {
        this.rb.error = e instanceof SyntaxError ? 'That file is not a clonarr backup.' : e.message;
        return;
      }
      return this.rbLoadPreview();
    },
    async rbLoadPreview() {
      const rb = this.rb;
      rb.busy = true;
      rb.error = '';
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(rb.inst.id) + '/restore/preview', {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(rb.source),
        });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        if (this.rb !== rb) return;
        const p = data.preview;
        const pick = { formats: {}, profiles: {}, modes: {}, naming: false, sizes: false, remove: {} };
        for (const f of p.formats) pick.formats[f.name] = f.status !== 'same';
        // A backup taken before a restore is there to undo it, so its
        // profiles go back exactly as they were, not onto today's guide.
        const undo = data.backup && data.backup.kind === 'before-restore';
        for (const pr of p.profiles) {
          pick.modes[pr.name] = !undo && pr.managed && pr.managed.ruleNow && !pr.managed.willError ? 'rule' : 'exact';
        }
        rb.info = data.backup;
        rb.preview = p;
        rb.pick = pick;
        for (const pr of p.profiles) pick.profiles[pr.name] = this.rbChanges(pr);
        pick.naming = !!p.naming && p.naming.status !== 'same';
        pick.sizes = !!p.sizes && p.sizes.status !== 'same';
        rb.more = {};
        rb.step = 'preview';
      } catch (e) {
        rb.error = 'Could not compare the backup with ' + rb.inst.name + ': ' + e.message;
      } finally {
        rb.busy = false;
      }
    },
    rbMode(p) {
      return p.managed ? this.rb.pick.modes[p.name] : 'exact';
    },
    // What restoring a profile would change: in rule mode what the sync
    // would do now, else how the file differs from the Arr.
    // Undoing a restore also lists how the sync rule goes back.
    rbLines(p) {
      if (this.rbMode(p) === 'rule') return (p.managed.will || []).concat(p.managed.rule || []);
      return (p.diff || []).concat((p.managed && p.managed.back) || []);
    },
    rbStatus(p) {
      if (this.rbMode(p) === 'rule') return !p.managed.profileNow ? 'added' : (this.rbLines(p).length ? 'changed' : 'same');
      if (p.status === 'same' && p.managed && (p.managed.back || []).length) return 'changed';
      return p.status;
    },
    rbChanges(p) {
      return this.rbStatus(p) !== 'same';
    },
    // Choosing how to restore a profile ticks it when that way changes it,
    // and unticks it when it would change nothing.
    rbSetMode(p, mode) {
      this.rb.pick.modes = { ...this.rb.pick.modes, [p.name]: mode };
      this.rb.pick.profiles = { ...this.rb.pick.profiles, [p.name]: this.rbChanges(p) };
    },
    rbStatusText(s) {
      return { added: 'Not in the Arr now', changed: 'Differs', same: 'Same as now' }[s] || '';
    },
    rbFormatCounts() {
      const f = this.rb.preview.formats;
      const n = s => f.filter(x => x.status === s).length;
      return [n('changed') + ' differ', n('added') + ' not in the Arr now', n('same') + ' the same'].join(', ');
    },
    rbAll(what, on) {
      const p = this.rb.preview;
      if (what === 'formats') {
        for (const f of p.formats) this.rb.pick.formats[f.name] = on && f.status !== 'same';
      } else {
        for (const pr of p.profiles) this.rb.pick.profiles[pr.name] = on;
      }
    },
    // Profiles in the Arr that score a format and are not written by
    // this restore.
    rbUsedBy(f) {
      return (f.usedBy || []).filter(n => !Object.keys(this.rb.pick.profiles).some(k => this.rb.pick.profiles[k] && k.toLowerCase() === n.toLowerCase()));
    },
    rbRuleModeTicked() {
      const pk = this.rb.pick;
      return Object.keys(pk.profiles).some(n => pk.profiles[n] && pk.modes[n] === 'rule' && (this.rb.preview.profiles.find(p => p.name === n) || {}).managed);
    },
    rbSelection() {
      const pk = this.rb.pick;
      const on = m => Object.keys(m).filter(k => m[k]);
      return {
        formats: on(pk.formats),
        profiles: on(pk.profiles).map(name => ({ name, mode: pk.modes[name] || 'exact' })),
        naming: !!pk.naming,
        sizes: !!pk.sizes,
        removeFormats: this.rb.showRemove ? on(pk.remove) : [],
      };
    },
    rbCount() {
      if (!this.rb.preview) return 0;
      const s = this.rbSelection();
      return s.formats.length + s.profiles.length + (s.naming ? 1 : 0) + (s.sizes ? 1 : 0) + s.removeFormats.length;
    },
    async rbApply() {
      const rb = this.rb;
      const sel = this.rbSelection();
      const lines = [];
      if (!rb.preview.sameInstance) lines.push('This backup is from ' + (rb.info.target.instanceName || 'another instance') + '. You are restoring it onto ' + rb.inst.name + '.');
      lines.push('clonarr first saves a backup of ' + rb.inst.name + ' as it is now, so you can undo this.');
      if (sel.removeFormats.length) lines.push(sel.removeFormats.length + ' custom ' + (sel.removeFormats.length === 1 ? 'format is' : 'formats are') + ' deleted: ' + sel.removeFormats.join(', ') + '.');
      const ok = await new Promise(resolve => {
        this.confirmModal = {
          show: true, title: 'Restore ' + this.rbCount() + (this.rbCount() === 1 ? ' item' : ' items') + ' onto ' + rb.inst.name,
          message: lines.join(' '), confirmLabel: 'Restore', onConfirm: () => resolve(true), onCancel: () => resolve(false),
        };
      });
      if (!ok || this.rb !== rb) return;
      rb.busy = true;
      rb.error = '';
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(rb.inst.id) + '/restore/apply', {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ...rb.source, ...sel }),
        });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        rb.result = { done: data.done || [], errors: data.errors || [], safety: data.safety || null };
        rb.step = 'done';
        if (typeof this.loadAutoSyncRules === 'function') this.loadAutoSyncRules();
      } catch (e) {
        rb.error = e instanceof TypeError
          ? 'The connection to clonarr was lost before the restore answered. It may still have run: check the backups of ' + rb.inst.name + ' for one marked Before a restore, and the instance itself, before you try again.'
          : e.message;
      } finally {
        rb.busy = false;
      }
    },
  },
};
