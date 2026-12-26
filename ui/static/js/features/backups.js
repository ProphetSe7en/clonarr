// Backup & Restore: backups of each Radarr or Sonarr instance kept on disk.
export default {
  state: {
    backupsList: { radarr: null, sonarr: null },
    backupsError: { radarr: '', sonarr: '' },
    backupsBusy: {},
    backupsOpen: { radarr: '', sonarr: '' },
    // Restore from a backup (the restore window).
    rb: { show: false },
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
      const parts = [s.profiles + ' ' + (s.profiles === 1 ? 'profile' : 'profiles'), s.customFormats + ' ' + (s.customFormats === 1 ? 'format' : 'formats')];
      if (s.naming) parts.push('naming');
      if (s.qualitySizes) parts.push('quality sizes');
      if (s.syncRules) parts.push(s.syncRules + ' sync ' + (s.syncRules === 1 ? 'rule' : 'rules'));
      return parts.join(', ');
    },
    backupKindText(b) {
      if (b.schemaVersion < 2) return 'Older download';
      return { manual: 'By hand', scheduled: 'Scheduled', 'before-restore': 'Before a restore' }[b.kind] || '';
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
          message: 'Delete the backup of ' + (b.target.instanceName || 'this instance') + ' from ' + when + ' (' + this.backupWhat(b) + ')? The file is removed from the backups folder.',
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
        for (const pr of p.profiles) {
          pick.modes[pr.name] = pr.managed && pr.managed.ruleNow && !pr.managed.willError ? 'rule' : 'exact';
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
    rbLines(p) {
      if (this.rbMode(p) === 'rule') return p.managed.will || [];
      return p.diff || [];
    },
    rbStatus(p) {
      if (this.rbMode(p) === 'rule') return !p.managed.profileNow ? 'added' : ((p.managed.will || []).length ? 'changed' : 'same');
      return p.status;
    },
    rbChanges(p) {
      return this.rbStatus(p) !== 'same';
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
