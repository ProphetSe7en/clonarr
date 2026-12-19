// Manage an ignore tag: lists the titles of an instance with whether each
// carries the tag, lets the user tick and untick them, and saves the
// difference through the Arr. The tag is made on save when the Arr does not
// have it yet.

const TAG_MANAGE_PAGE = 100;

export default {
  state: {
    tagManage: { open: false, instId: '', instName: '', app: '', tag: '', exists: false, items: null, had: {}, on: {},
      loading: false, saving: false, error: '', text: '', only: false, shown: TAG_MANAGE_PAGE },
  },
  methods: {
    async openTagManage(inst, tag) {
      const label = String(tag || '').trim().toLowerCase();
      if (!inst || !/^[a-z0-9-]+$/.test(label)) {
        this.showToast('Set a tag first: letters, digits and - only.', 'error', 5000);
        return;
      }
      this.tagManage = { open: true, instId: inst.id, instName: inst.name, app: inst.type, tag: label, exists: false, items: null,
        had: {}, on: {}, loading: true, saving: false, error: '', text: '', only: false, shown: TAG_MANAGE_PAGE };
      await this._tagManageLoad(inst.id, label);
    },

    async _tagManageLoad(id, label) {
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(id) + '/tagged?tag=' + encodeURIComponent(label));
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        if (!this.tagManage.open || this.tagManage.instId !== id || this.tagManage.tag !== label) return;
        this._tagManageSet(data);
      } catch (e) {
        if (this.tagManage.instId !== id || this.tagManage.tag !== label) return;
        this.tagManage = { ...this.tagManage, loading: false, error: e.message };
      }
    },

    _tagManageSet(data) {
      const had = {};
      for (const it of data.items || []) if (it.tagged) had[it.id] = true;
      this.tagManage = { ...this.tagManage, exists: !!data.exists, items: data.items || [], had, on: { ...had }, loading: false, error: '' };
    },

    tagManageNoun() {
      return this.tagManage.app === 'sonarr' ? 'series' : 'movies';
    },

    tagManageList() {
      const needle = this.tagManage.text.trim().toLowerCase();
      let items = this.tagManage.items || [];
      if (this.tagManage.only) items = items.filter(i => this.tagManage.on[i.id]);
      return needle ? items.filter(i => (i.title || '').toLowerCase().includes(needle)) : items;
    },

    tagManageToggle(id) {
      const on = { ...this.tagManage.on };
      if (on[id]) delete on[id]; else on[id] = true;
      this.tagManage = { ...this.tagManage, on };
    },

    // Ticks or unticks every title the search shows.
    tagManageAll(value) {
      const on = { ...this.tagManage.on };
      for (const it of this.tagManageList()) { if (value) on[it.id] = true; else delete on[it.id]; }
      this.tagManage = { ...this.tagManage, on };
    },

    _tagManageDiff() {
      const t = this.tagManage, add = [], remove = [];
      for (const it of t.items || []) {
        if (t.on[it.id] && !t.had[it.id]) add.push({ id: it.id, title: it.title });
        if (!t.on[it.id] && t.had[it.id]) remove.push({ id: it.id, title: it.title });
      }
      return { add, remove };
    },

    tagManageCount() {
      const n = Object.keys(this.tagManage.on).length;
      return n.toLocaleString() + ' of ' + (this.tagManage.items || []).length.toLocaleString() + ' ' + this.tagManageNoun() + ' tagged ' + this.tagManage.tag;
    },

    tagManageChanges() {
      const d = this._tagManageDiff();
      const parts = [];
      if (d.add.length) parts.push(d.add.length + ' to tag');
      if (d.remove.length) parts.push(d.remove.length + ' to untag');
      return parts.join(', ');
    },

    async tagManageSave() {
      const t = this.tagManage, d = this._tagManageDiff();
      if (t.saving || (!d.add.length && !d.remove.length)) return;
      this.tagManage = { ...t, saving: true };
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(t.instId) + '/tagged', {
          method: 'PUT', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ tag: t.tag, add: d.add, remove: d.remove }),
        });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        if (this.tagManage.instId !== t.instId) return;
        if (data.warning) {
          this.showToast('Saved in ' + t.instName + ', but ' + data.warning.charAt(0).toLowerCase() + data.warning.slice(1) + '.', 'error', 10000);
          this.tagManageClose();
          return;
        }
        this.showToast('Saved in ' + t.instName + ': ' + [d.add.length ? d.add.length + ' tagged' : '', d.remove.length ? d.remove.length + ' untagged' : ''].filter(Boolean).join(', ') + '.', 'success', 4000);
        this.tagManageClose();
      } catch (e) {
        this.tagManage = { ...this.tagManage, saving: false };
        this.showToast('Could not save: ' + e.message, 'error', 10000);
      }
    },

    tagManageClose() {
      this.tagManage = { ...this.tagManage, open: false, items: null, had: {}, on: {} };
    },
  },
};
