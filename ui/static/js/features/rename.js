// Rename check (read only): asks Radarr/Sonarr which files and folders it
// would name differently and lists them, with the ones to look at first
// marked. Nothing here renames; the scan runs in the backend and this
// module polls it.

const RENAME_DEFAULTS = { ignoreCase: false, ignorePunctuation: false, checkParse: true, ignoreTag: '' };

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
  },
  methods: {
    renameInstanceName() {
      const inst = (this.instances || []).find(i => i.id === this.renameInstanceId);
      return inst ? inst.name : '';
    },

    async openRenameCheck(appType) {
      const id = this.mediaInstanceId[appType];
      if (!id) return;
      this.renameInstanceId = id;
      this.renameOpen = true;
      this.renameExpanded = {};
      this.renameFilter = 'all';
      this.renameKind = '';
      this.renameType = '';
      this.renameSearch = '';
      await this.renameFetch();
    },

    closeRenameCheck() {
      this.renameOpen = false;
      this._renameStopPoll();
    },

    async renameFetch() {
      const id = this.renameInstanceId;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/rename/scan');
        if (!resp.ok) throw new Error((await resp.json().catch(() => ({}))).error || 'HTTP ' + resp.status);
        const scan = await resp.json();
        if (id !== this.renameInstanceId) return;
        this.renameScan = scan.never ? null : scan;
        // Each instance shows the options of its own last check; one that
        // was never checked starts from the defaults.
        this.renameOpts = scan.options ? { ...RENAME_DEFAULTS, ...scan.options } : { ...RENAME_DEFAULTS };
        if (scan.running) this._renameStartPoll(); else this._renameStopPoll();
      } catch (e) {
        this._renameStopPoll();
        this.showToast('Could not read the rename check: ' + e.message, 'error', 8000);
      }
    },

    async startRenameCheck() {
      if (this.renameStarting) return;
      this.renameStarting = true;
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(this.renameInstanceId) + '/rename/scan', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(this.renameOpts),
        });
        if (!resp.ok) {
          const err = await resp.json().catch(() => ({}));
          this.showToast(err.error || 'Could not start the check', 'error', 8000);
          return;
        }
        this.renameScan = await resp.json();
        this.renameExpanded = {};
        this._renameStartPoll();
      } finally {
        this.renameStarting = false;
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
      return !!((it.folder && it.folder.irregular && it.folder.irregular.length) || (it.files || []).some(f => f.holds && f.holds.length));
    },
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

    renameFileMatches(f) {
      if (this.renameKind && f.kind !== this.renameKind) return false;
      if (this.renameFilter === 'held' && !this.renameFileHeld(f)) return false;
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
      const files = (it.files || []).filter(f => this.renameFileMatches(f));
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
      return new Date(s.finished).toLocaleString();
    },
  },
};
