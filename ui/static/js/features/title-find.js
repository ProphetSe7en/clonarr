// Find for a title filter: lists the titles of an instance's library and
// how many the filter text matches. Clicking a title takes it as the text;
// Apply hands the text back to the field it was opened from. Matching is
// the same as the server's: the title contains the text, capitals aside.

const TITLE_FIND_PAGE = 100;

export default {
  state: {
    titleFind: { open: false, instId: '', instName: '', app: '', items: null, loading: false, error: '', text: '', shown: TITLE_FIND_PAGE },
  },
  methods: {
    // onApply(text) is called with the text when the user applies it.
    async openTitleFind(inst, text, onApply) {
      this._titleFindApply = onApply;
      this.titleFind = { open: true, instId: inst.id, instName: inst.name, app: inst.type, items: null, loading: true, error: '',
        text: text || '', shown: TITLE_FIND_PAGE };
      try {
        const resp = await fetch('/api/instances/' + encodeURIComponent(inst.id) + '/titles');
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        if (this.titleFind.instId !== inst.id) return;
        this.titleFind = { ...this.titleFind, items: data || [], loading: false };
      } catch (e) {
        if (this.titleFind.instId !== inst.id) return;
        this.titleFind = { ...this.titleFind, loading: false, error: e.message };
      }
    },

    titleFindNoun() {
      return this.titleFind.app === 'sonarr' ? 'series' : 'movies';
    },

    titleFindMatches() {
      const needle = this.titleFind.text.trim().toLowerCase();
      const items = this.titleFind.items || [];
      return needle ? items.filter(i => (i.title || '').toLowerCase().includes(needle)) : items;
    },

    titleFindCount() {
      const all = (this.titleFind.items || []).length, n = this.titleFindMatches().length;
      if (!this.titleFind.text.trim()) return 'No filter: all ' + all.toLocaleString() + ' ' + this.titleFindNoun();
      return n.toLocaleString() + ' of ' + all.toLocaleString() + ' ' + this.titleFindNoun() + ' match';
    },

    titleFindApply() {
      const fn = this._titleFindApply;
      // A title picked from the list can be longer than the field allows.
      const text = [...this.titleFind.text.trim()].slice(0, 200).join('').trim();
      this.titleFindClose();
      if (fn) fn(text);
    },

    titleFindClose() {
      this.titleFind = { ...this.titleFind, open: false, items: null };
      this._titleFindApply = null;
    },
  },
};
