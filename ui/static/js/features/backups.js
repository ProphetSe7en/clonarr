// Backup & Restore: backups of each Radarr or Sonarr instance kept on disk.
export default {
  state: {
    backupsList: { radarr: null, sonarr: null },
    backupsError: { radarr: '', sonarr: '' },
    backupsBusy: {},
    backupsOpen: { radarr: '', sonarr: '' },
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
  },
};
