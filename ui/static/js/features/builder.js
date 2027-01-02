// Profile Builder: builds and edits a saved profile of your own (an imported
// profile with a builder block). It has its own state and code and does not
// use the Profile Editor's, so work here cannot change what the editor does.
// It borrows the editor's look (CSS classes) and the shared quality editor,
// which binds its 'builder' target to pb.qualityItems / pb.qualityEditorOpen.
//
// The profile is what GET /api/builder/{app}/start returns. formatItems is
// the truth for what syncs: a format is on when it is in formatItems, with
// that score. builder.roles / builder.groups say where a format sits in the
// guide's model (profile format, or a member of a cf-group); users do not see
// roles, they see on/off and a score.

import { cfgbMD5 } from './cf-group-builder.js';
import { copyToClipboard } from '../utils/clipboard.js';

// Every quality in Radarr and Sonarr, highest first, for a profile that has
// none yet when no instance can be read.
const BLD_ALL_QUALITIES = {
  radarr: ['BR-DISK', 'Raw-HD', 'Remux-2160p', 'Bluray-2160p', 'WEBRip-2160p', 'WEBDL-2160p',
    'HDTV-2160p', 'Remux-1080p', 'Bluray-1080p', 'WEBRip-1080p', 'WEBDL-1080p', 'HDTV-1080p',
    'Bluray-720p', 'WEBRip-720p', 'WEBDL-720p', 'HDTV-720p',
    'Bluray-576p', 'Bluray-480p', 'WEBRip-480p', 'WEBDL-480p',
    'DVD-R', 'DVD', 'SDTV', 'DVDSCR', 'REGIONAL', 'TELECINE', 'TELESYNC', 'CAM', 'WORKPRINT', 'Unknown'],
  sonarr: ['Bluray-2160p Remux', 'Bluray-2160p', 'WEBDL-2160p', 'WEBRip-2160p', 'HDTV-2160p',
    'Bluray-1080p Remux', 'Bluray-1080p', 'WEBDL-1080p', 'WEBRip-1080p', 'Bluray-720p', 'WEBDL-720p',
    'WEBRip-720p', 'Raw-HD', 'HDTV-1080p', 'HDTV-720p', 'Bluray-576p', 'Bluray-480p', 'DVD',
    'WEBDL-480p', 'WEBRip-480p', 'SDTV', 'Unknown'],
};

function clone(v) { return v == null ? v : JSON.parse(JSON.stringify(v)); }

export default {
  state: {
    bldOpen: false,
    bldApp: 'radarr',
    bldLoading: false,
    bldSaving: false,
    bldProfile: null,    // the profile being built (qualities live in pb.qualityItems)
    bldEditId: '',       // id of the stored profile Save updates; '' = not saved yet
    bldBaseline: '',     // snapshot at open / last save, for the unsaved-changes check
    bldCatalog: null,    // GET /api/trash/{app}/all-cfs for bldApp
    bldIndex: {},        // format id -> { cf, groupId, category }
    bldGroupIndex: {},   // cf-group id -> picker group (with category)
    bldPresets: [],
    bldSearch: '',
    // Formats area, laid out like the Profile Editor: a tab ('profile' =
    // what the profile has, 'add' = everything else), the sidebar item
    // shown ('__profile', '__all', 'sec:<category>' or a group key), which
    // sidebar sections are open, groups shown on the Profile tab this
    // session (kept there when switched off), and the formats a group had
    // when it was switched off, so switching it on again brings them back.
    bldNavTab: 'profile',
    bldNav: '__profile',
    bldNavOpen: {},
    bldSeenGroups: {},
    bldGroupStash: {},
    bldStart: { show: false, app: 'radarr', kind: 'trash', id: '', text: '', loading: false, error: '' },
    bldArrProfiles: { app: '', loading: false, list: [], failed: [] },
    bldSaveAs: { show: false, name: '', error: '' },
    bldExport: { show: false, loading: false, data: null, error: '', open: {}, confirmed: false, downloading: false, placements: {}, prTitle: '', titleEdited: false, purpose: '' },
    bldAddChoice: { key: '', id: '', where: 'profile', gid: '', role: 'required' },
  },

  methods: {
    // --- Opening -------------------------------------------------------------

    // New profile: ask where to start.
    // Opening the builder replaces what is open in it and closes the Profile
    // Editor. Ask first when either has changes that are not saved; then()
    // runs when it is fine to go on.
    _bldConfirmLeave(then) {
      const editorDirty = this.profileDetail && typeof this.profileDetailIsDirty === 'function' && this.profileDetailIsDirty();
      const builderDirty = this.bldOpen && this.bldDirty();
      if (!editorDirty && !builderDirty) return true;
      this.confirmModal = {
        show: true,
        title: 'Discard changes?',
        message: builderDirty
          ? 'The profile open in the Profile Builder has changes that are not saved.'
          : 'The profile open in the editor has changes that are not saved.',
        confirmLabel: 'Discard',
        onConfirm: () => then(),
      };
      return false;
    },

    openBuilderStart(appType, confirmed = false) {
      if (!confirmed && !this._bldConfirmLeave(() => this.openBuilderStart(appType, true))) return;
      const app = appType || this.activeAppType || 'radarr';
      this.bldStart = { show: true, app, kind: 'trash', id: '', text: '', loading: false, error: '' };
      this.bldArrProfiles = { app: '', loading: false, list: [], failed: [] };
      if (!this.importedProfiles?.[app]) this.loadImportedProfiles?.(app);
    },

    bldStartChoices() {
      const app = this.bldStart.app;
      const byName = (a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' });
      switch (this.bldStart.kind) {
        case 'trash':
          return (this.trashProfiles?.[app] || []).map(p => ({ id: p.trashId, name: p.name })).sort(byName);
        case 'imported':
          return (this.importedProfiles?.[app] || []).map(p => ({ id: p.id, name: p.name })).sort(byName);
        case 'rule':
          return typeof this.sandboxSyncRules === 'function' ? this.sandboxSyncRules(app) : [];
        case 'arr':
          return this.bldArrProfiles.app === app ? this.bldArrProfiles.list : [];
        default:
          return [];
      }
    },

    // The quality profiles in each Radarr or Sonarr instance of the start
    // dialog's app, read when "A profile in Radarr/Sonarr" is picked.
    async bldLoadArrProfiles() {
      const app = this.bldStart.app;
      const st = this.bldArrProfiles;
      if (st.loading || (st.app === app && st.list.length)) return;
      this.bldArrProfiles = { app, loading: true, list: [], failed: [] };
      const all = (this.instances || []).filter(i => i.type === app);
      // An instance already known to be offline is not waited for.
      const insts = all.filter(i => this.instanceStatus?.[i.id] !== 'failed');
      const list = [], failed = all.filter(i => !insts.includes(i)).map(i => i.name);
      await Promise.all(insts.map(async inst => {
        try {
          const r = await fetch('/api/instances/' + encodeURIComponent(inst.id) + '/profiles');
          if (!r.ok) throw new Error();
          for (const p of (await r.json()) || []) list.push({ id: inst.id + ':' + p.id, name: (all.length > 1 ? inst.name + ': ' : '') + p.name });
        } catch (_) { failed.push(inst.name); }
      }));
      list.sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }));
      if (this.bldStart.app === app) this.bldArrProfiles = { app, loading: false, list, failed, instances: all.length };
    },

    bldStartKindChange(kind) {
      this.bldStart.kind = kind;
      this.bldStart.id = '';
      this.bldStart.error = '';
      if (kind === 'arr') this.bldLoadArrProfiles();
    },

    async bldStartConfirm() {
      const s = this.bldStart;
      if (s.kind === 'file') {
        if (!(s.text || '').trim()) { s.error = 'Paste or upload a file first.'; return; }
      } else if (s.kind !== 'blank' && !s.id) { s.error = 'Pick what to start from.'; return; }
      s.loading = true; s.error = '';
      const from = s.kind === 'blank' ? 'blank' : `${s.kind}:${s.id}`;
      const err = await this.openBuilder(s.app, from, '', s.kind === 'file' ? s.text : null);
      s.loading = false;
      if (err) { s.error = err; return; }
      s.show = false;
      // A copy of a saved profile is a new profile: it gets its own name,
      // and never the guide id of the profile it copies.
      if (s.kind === 'imported' && this.bldProfile) {
        this.bldProfile.name = this.bldProfile.name + ' (Copy)';
        const g = this.bldProfile.builder.guide || {};
        delete g.trashId;
        delete g.idLocked;
        if (this.bldTrashMode()) { g.idLocked = false; g.trashId = this._bldGuideIdFor(this.bldProfile.name); }
        this.bldProfile.builder.guide = g;
      }
    },

    // Read an uploaded file into the start dialog's text box.
    bldStartFileChange(event) {
      const file = event.target.files && event.target.files[0];
      if (!file) return;
      const reader = new FileReader();
      reader.onload = () => { this.bldStart.text = String(reader.result || ''); this.bldStart.error = ''; };
      reader.onerror = () => { this.bldStart.error = 'Could not read that file.'; };
      reader.readAsText(file);
      event.target.value = '';
    },

    // Edit a saved profile: Save updates it.
    editBuilderProfile(appType, p, confirmed = false) {
      if (!p?.id) return;
      if (!confirmed && !this._bldConfirmLeave(() => this.editBuilderProfile(appType, p, true))) return;
      this.openBuilder(appType, 'imported:' + p.id, p.id).then(err => {
        if (err) this.showToast(err, 'error', 8000);
      });
    },

    // Loads the start profile and shows the builder. Returns an error text,
    // or '' when it opened.
    // With fileContent, the start is made from that file instead.
    async openBuilder(app, from, editId, fileContent = null) {
      this.bldLoading = true;
      try {
        const r = fileContent !== null
          ? await fetch(`/api/builder/${app}/start-file`, {
              method: 'POST',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({ content: fileContent }),
            })
          : await fetch(`/api/builder/${app}/start?from=${encodeURIComponent(from)}`);
        const res = await r.json().catch(() => ({}));
        if (!r.ok) return res.error || 'Could not open the Profile Builder.';
        const wrapped = fileContent !== null || from.startsWith('arr:');
        const data = wrapped ? res.profile : res;
        const dropped = wrapped ? (res.dropped || []) : [];
        await this._bldLoadCatalog(app);
        this.loadConflicts?.(app);
        if (!this.autoSyncRules?.length) this.loadAutoSyncRules?.();
        const p = data;
        p.formatItems = p.formatItems || {};
        p.formatComments = p.formatComments || {};
        p.builder = p.builder || {};
        p.builder.roles = p.builder.roles || {};
        p.builder.groups = p.builder.groups || {};
        p.scoreSet = p.scoreSet || '';
        this.profileDetail = null;
        this.bldApp = app;
        this.bldEditId = editId || '';
        this.bldProfile = p;
        this.bldSearch = '';
        this.bldNavTab = 'profile';
        this.bldNav = '__profile';
        this.bldNavOpen = {};
        this.bldGroupStash = {};
        this.bldAddChoiceCancel();
        this.bldSeenGroups = Object.fromEntries(this.bldGroups().map(g => [g.groupTrashId, true]));
        this.pb = { ...this.pb, appType: app, qualityItems: clone(p.qualities || []), qualityEditorOpen: false };
        this._bldEnsureQualityIds();
        this._bldInitGuide();
        this.bldBaseline = this._bldSnapshot();
        this.activeAppType = app;
        this.currentSection = 'advanced';
        this.advancedTab = 'builder';
        this.bldOpen = true;
        window.scrollTo?.(0, 0);
        if (dropped.length) {
          const list = dropped.slice(0, 10).join(', ') + (dropped.length > 10 ? ` and ${dropped.length - 10} more` : '');
          const how = from.startsWith('arr:')
            ? 'Add those custom formats to Clonarr first (Custom Formats) to bring them along.'
            : 'Import the file with Import sync rule to bring its own custom formats along.';
          this.showToast(`Left out, not known here: ${list}. ${how}`, 'warning', 12000);
        }
        return '';
      } catch (e) {
        return 'Could not open the Profile Builder: ' + e.message;
      } finally {
        this.bldLoading = false;
      }
    },

    // Loaded on every open, so formats made or pulled since show up.
    async _bldLoadCatalog(app) {
      const [cr, pr] = await Promise.all([
        fetch(`/api/trash/${app}/all-cfs`),
        fetch(`/api/trash/${app}/quality-presets`),
      ]);
      const cat = cr.ok ? await cr.json() : { categories: [], scoreSets: [] };
      this.bldPresets = pr.ok ? await pr.json() : [];
      const index = {}, groups = {};
      for (const c of cat.categories || []) {
        for (const g of c.groups || []) {
          const gid = g.groupTrashId || '';
          if (gid) groups[gid] = { ...g, category: c.category };
          for (const cf of g.cfs || []) {
            // A format can sit in more than one group; the first one is
            // where it is shown when nothing else says otherwise.
            if (!index[cf.trashId]) index[cf.trashId] = { cf, groupId: gid, category: c.category };
          }
        }
      }
      cat._app = app;
      if (this.bldTrashMode() && !this.getQualitySizes?.(app)?.length) await this.loadQualitySizes?.(app);
      this.bldCatalog = cat;
      this.bldIndex = index;
      this.bldGroupIndex = groups;
    },

    // --- Closing -------------------------------------------------------------

    // The builder shows on its own tab for its own app; elsewhere it waits,
    // open, until you come back or close it.
    bldVisible() {
      return this.bldOpen && !!this.bldProfile && this.currentSection === 'advanced'
        && this.advancedTab === 'builder' && this.activeAppType === this.bldApp;
    },

    bldDirty() {
      return this.bldOpen && this._bldSnapshot() !== this.bldBaseline;
    },

    closeBuilder(force = false) {
      if (!force && this.bldDirty()) {
        this.confirmModal = {
          show: true,
          title: 'Discard changes?',
          message: 'This profile has changes that are not saved.',
          confirmLabel: 'Discard',
          onConfirm: () => this.closeBuilder(true),
        };
        return;
      }
      if (this.pb?.qualityEditorOpen) { this.pb.qualityEditorOpen = false; this.qsCloseSharedState?.(); }
      this.bldOpen = false;
      this.bldProfile = null;
      this.bldEditId = '';
    },

    _bldSnapshot() {
      const p = this.bldProfile;
      if (!p) return '';
      // Names and roles of formats that are off are bookkeeping: turning a
      // format on and off again is not a change. A required / optional
      // choice made by hand is a change even on a format that is off.
      const roles = {};
      for (const [id, r] of Object.entries(p.builder.roles || {})) if (id in p.formatItems || r.edited) roles[id] = r;
      const { formatComments, builder, ...rest } = p;
      // Key order is not a change: a format or group switched off and on
      // again comes back at the end of its object.
      const sorted = o => Object.fromEntries(Object.entries(o || {}).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));
      return JSON.stringify([
        { ...rest, formatItems: sorted(rest.formatItems) },
        { ...builder, roles: sorted(roles), groups: sorted(builder.groups) },
        this._bldQualities(),
      ]);
    },

    // --- Formats -------------------------------------------------------------

    bldOn(id) { return !!this.bldProfile && Object.prototype.hasOwnProperty.call(this.bldProfile.formatItems, id); },

    bldCF(id) {
      const hit = this.bldIndex[id];
      if (hit) return hit.cf;
      return { trashId: id, name: this.bldProfile?.formatComments?.[id] || id, trashScores: {}, _unknown: true };
    },

    // The score set's score for a format, as sync and the guide use it.
    bldSetScore(id) {
      const s = this.bldCF(id).trashScores || {};
      const set = this.bldProfile?.scoreSet || '';
      if (set && s[set] !== undefined) return s[set];
      if (s.default !== undefined) return s.default;
      return 0;
    },

    bldScore(id) { return this.bldOn(id) ? this.bldProfile.formatItems[id] : this.bldSetScore(id); },

    bldSetFormatScore(id, raw) {
      const v = parseInt(raw, 10);
      if (!this.bldOn(id) || Number.isNaN(v)) return;
      this.bldProfile.formatItems = { ...this.bldProfile.formatItems, [id]: v };
    },

    bldResetScore(id) { this.bldSetFormatScore(id, this.bldSetScore(id)); },

    // Turns a format on or off. groupId is the group it was switched in, so
    // a format added from a group gets that group as its place.
    bldToggle(id, groupId = '') {
      const p = this.bldProfile;
      const items = { ...p.formatItems };
      if (this.bldOn(id)) {
        delete items[id];
        p.formatItems = items;
        return;
      }
      items[id] = this.bldSetScore(id);
      const g = groupId ? this.bldGroupIndex[groupId] : null;
      // Pick-one group: the others in it go off.
      if (g?.exclusive) {
        const listed = g.cfs || [];
        for (const cf of [...listed, ...this._bldGroupExtras(groupId, listed)]) if (cf.trashId !== id) delete items[cf.trashId];
      }
      p.formatItems = items;
      if (!p.formatComments[id]) p.formatComments = { ...p.formatComments, [id]: this.bldCF(id).name };
      if (!p.builder.roles[id]) {
        const cf = g ? (g.cfs || []).find(c => c.trashId === id) : null;
        const role = g
          ? { role: 'group', group: groupId, required: !!cf?.required, default: !cf?.required && !!cf?.cfDefault }
          : { role: 'formatItem' };
        p.builder.roles = { ...p.builder.roles, [id]: role };
      }
      this._bldWarnConflicts(id);
    },

    _bldWarnConflicts(id) {
      const sets = this.conflictsData?.[this.bldApp]?.custom_formats;
      if (!sets) return;
      const clash = [];
      for (const set of sets) {
        if (!set.some(c => c.trash_id === id)) continue;
        for (const c of set) if (c.trash_id !== id && this.bldOn(c.trash_id)) clash.push(this.bldCF(c.trash_id).name);
      }
      if (clash.length) {
        this.showToast(`${this.bldCF(id).name} should not be on together with ${clash.join(', ')} (TRaSH-Guides conflicts list).`, 'warning', 9000);
      }
    },

    // Formats that are the profile's own (formatItems in the guide's model):
    // every format with that role, and every on format with no group here.
    bldProfileFormats() {
      const p = this.bldProfile;
      if (!p) return [];
      const shown = new Set(this.bldGroups().flatMap(g => (g.cfs || []).map(c => c.trashId)));
      const ids = new Set();
      for (const [id, r] of Object.entries(p.builder.roles)) if (r.role === 'formatItem') ids.add(id);
      for (const id of Object.keys(p.formatItems)) if (!shown.has(id)) ids.add(id);
      const order = p.builder.formatItemsOrder || [];
      const pos = id => { const i = order.indexOf(id); return i < 0 ? 1e6 : i; };
      return [...ids]
        .filter(id => !shown.has(id) || p.builder.roles[id]?.role === 'formatItem')
        .map(id => this.bldCF(id))
        .sort((a, b) => pos(a.trashId) - pos(b.trashId) || a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }));
    },

    // The order the profile's own formats are written in (formatItems in the
    // guide file). Moves an on format one place up (-1) or down (+1) among
    // the on formats and pins the whole list, so the order is saved.
    bldMoveOrder(id, dir) {
      const b = this.bldProfile.builder;
      const list = this.bldProfileFormats().filter(cf => this.bldOn(cf.trashId)).map(cf => cf.trashId);
      const i = list.indexOf(id), j = i + dir;
      if (i < 0 || j < 0 || j >= list.length) return;
      [list[i], list[j]] = [list[j], list[i]];
      for (const fid of list) if (!b.roles[fid]) b.roles[fid] = { role: 'formatItem' };
      b.formatItemsOrder = list;
    },

    bldOrderPos(id) {
      return this.bldProfileFormats().filter(cf => this.bldOn(cf.trashId)).findIndex(cf => cf.trashId === id);
    },

    // Groups in this profile, in the catalog's order: included ones, and any
    // group a format in the profile has as its place. Formats that are the
    // profile's own are listed once, under Profile formats, not in a group.
    bldGroups() {
      const p = this.bldProfile;
      if (!p) return [];
      const ids = new Set(Object.entries(p.builder.groups).filter(([, g]) => g.included).map(([id]) => id));
      for (const [id, r] of Object.entries(p.builder.roles)) {
        if (r.role === 'group' && r.group && this.bldOn(id)) ids.add(r.group);
      }
      const out = [];
      for (const c of this.bldCatalog?.categories || []) {
        for (const g of c.groups || []) {
          if (!g.groupTrashId || !ids.has(g.groupTrashId)) continue;
          const cfs = (g.cfs || []).filter(cf => p.builder.roles[cf.trashId]?.role !== 'formatItem');
          out.push({ ...g, category: c.category, cfs: [...cfs, ...this._bldGroupExtras(g.groupTrashId, g.cfs || [])] });
        }
      }
      return out;
    },

    bldGroupOnCount(g) { return (g.cfs || []).filter(cf => this.bldOn(cf.trashId)).length; },

    // Formats placed in group gid in this builder that the guide's group
    // does not list (listed is the group's own formats).
    _bldGroupExtras(gid, listed) {
      const p = this.bldProfile;
      if (!p || !gid) return [];
      const have = new Set(listed.map(c => c.trashId));
      return Object.entries(p.builder.roles)
        .filter(([id, r]) => r.role === 'group' && r.group === gid && !have.has(id))
        .map(([id]) => ({ ...this.bldCF(id), _added: true }));
    },

    // Whether a format is required, or optional and on by default, in group
    // gid as this profile exports it: the choice made here, else the guide's.
    bldReq(cf, gid) {
      const r = this.bldProfile?.builder.roles[cf.trashId];
      if (r?.role === 'group' && r.group === gid && r.edited) return !!r.required;
      return !!cf.required;
    },

    bldDef(cf, gid) {
      const r = this.bldProfile?.builder.roles[cf.trashId];
      if (r?.role === 'group' && r.group === gid && r.edited) return !r.required && !!r.default;
      return !cf.required && !!cf.cfDefault;
    },

    bldGroupRoleValue(cf, gid) { return this.bldReq(cf, gid) ? 'required' : (this.bldDef(cf, gid) ? 'default' : 'optional'); },

    // Whether the choice for a format differs from what the group file says.
    bldGroupRoleChanged(cf, gid) {
      if (cf._added) return true;
      return this.bldReq(cf, gid) !== !!cf.required || this.bldDef(cf, gid) !== (!cf.required && !!cf.cfDefault);
    },

    // Sets a format to required, optional and on by default, or optional in
    // group gid. This is a change to the group, so the export writes it into
    // the group file. Required turns the format on when the group is on.
    // In a pick-one group only one format can be required or on by default,
    // so choosing that for one makes the others optional. "remove" takes a
    // format added to the group here out again.
    bldSetGroupRole(cf, gid, value) {
      const p = this.bldProfile;
      if (!p || !gid) return;
      if (value === 'remove') {
        const roles = { ...p.builder.roles };
        delete roles[cf.trashId];
        const items = { ...p.formatItems };
        delete items[cf.trashId];
        p.builder.roles = roles;
        p.formatItems = items;
        return;
      }
      const roles = { ...p.builder.roles, [cf.trashId]: this._bldGroupRole(cf, gid, value) };
      const g = this.bldGroupIndex[gid];
      if (g?.exclusive && value !== 'optional') {
        const listed = g.cfs || [];
        for (const other of [...listed, ...this._bldGroupExtras(gid, listed)]) {
          if (other.trashId === cf.trashId || this.bldGroupRoleValue(other, gid) === 'optional') continue;
          roles[other.trashId] = this._bldGroupRole(other, gid, 'optional');
        }
      }
      p.builder.roles = roles;
      if (value === 'required' && this.bldGroupIncluded(gid) && !this.bldOn(cf.trashId)) this.bldToggle(cf.trashId, gid);
    },

    // A group role for a format; marked edited only where it differs from
    // what the group file says, so a later guide change is not undone.
    _bldGroupRole(cf, gid, value) {
      const required = value === 'required', def = value === 'default';
      const entry = (this.bldGroupIndex[gid]?.cfs || []).find(c => c.trashId === cf.trashId);
      const same = entry && !!entry.required === required && (!entry.required && !!entry.cfDefault) === def;
      return { role: 'group', group: gid, required, default: def, ...(same ? {} : { edited: true }) };
    },

    bldGroupDefaultOn(g) {
      const gr = this.bldProfile?.builder.groups[g.groupTrashId];
      return gr?.edited ? !!gr.default : !!g.defaultEnabled;
    },

    // Sets whether the group is on by default in the guide (the group file).
    bldSetGroupDefault(g, on) {
      const p = this.bldProfile;
      const gr = p?.builder.groups[g.groupTrashId];
      if (!gr?.included) return;
      const next = { ...gr, default: on };
      if (on !== !!g.defaultEnabled) next.edited = true;
      else delete next.edited;
      p.builder.groups = { ...p.builder.groups, [g.groupTrashId]: next };
    },

    // Groups in the profile, for the choices that place a format in one.
    bldIncludedGroups() { return this.bldGroups().filter(g => this.bldGroupIncluded(g.groupTrashId)); },

    // --- Formats layout (Profile Editor look) ---------------------------------

    // Every catalog group in catalog order, with a key: its guide id, or
    // category and name for the lists that have none (Other, your own).
    _bldAllGroups() {
      const out = [];
      for (const c of this.bldCatalog?.categories || []) {
        for (const g of c.groups || []) {
          out.push({
            ...g,
            key: g.groupTrashId || `x:${c.category}:${g.name}`,
            category: c.category,
            shortName: g.shortName || g.name,
          });
        }
      }
      return out;
    },

    bldGroupIncluded(groupId) { return !!this.bldProfile?.builder.groups[groupId]?.included; },

    // The Profile tab's groups: the profile's groups, and groups shown there
    // earlier this session. The profile's own formats are listed under
    // Profile formats, not in a group.
    bldProfileTabGroups() {
      const p = this.bldProfile;
      if (!p) return [];
      const ids = new Set([...this.bldGroups().map(g => g.groupTrashId), ...Object.keys(this.bldSeenGroups)]);
      return this._bldAllGroups()
        .filter(g => g.groupTrashId && ids.has(g.groupTrashId))
        .map(g => ({
          ...g,
          cfs: [...(g.cfs || []).filter(cf => p.builder.roles[cf.trashId]?.role !== 'formatItem'), ...this._bldGroupExtras(g.groupTrashId, g.cfs || [])],
        }));
    },

    // The Add formats tab: every other group, the Other lists and your own
    // custom formats.
    bldAddTabGroups() {
      const shown = new Set(this.bldProfileTabGroups().map(g => g.key));
      return this._bldAllGroups().filter(g => !shown.has(g.key) && (g.cfs || []).length);
    },

    bldTabGroups() { return this.bldNavTab === 'add' ? this.bldAddTabGroups() : this.bldProfileTabGroups(); },

    bldNavSections() {
      const out = [], at = {};
      for (const g of this.bldTabGroups()) {
        if (!(g.category in at)) { at[g.category] = out.length; out.push({ section: g.category, items: [] }); }
        out[at[g.category]].items.push(g);
      }
      return out;
    },

    bldNavSectionOpen(section) {
      const k = this.bldNavTab + ':' + section;
      if (k in this.bldNavOpen) return this.bldNavOpen[k];
      if (this.bldNav === 'sec:' + section) return true;
      if (this.bldNavTab === 'add') return this.bldTabGroups().some(g => g.key === this.bldNav && g.category === section);
      return true;
    },

    bldToggleNavSection(section) {
      const k = this.bldNavTab + ':' + section;
      this.bldNavOpen = { ...this.bldNavOpen, [k]: !this.bldNavSectionOpen(section) };
    },

    bldAnyNavOpen() { return this.bldNavSections().some(s => this.bldNavSectionOpen(s.section)); },

    bldToggleAllNav() {
      const open = !this.bldAnyNavOpen();
      const next = { ...this.bldNavOpen };
      for (const s of this.bldNavSections()) next[this.bldNavTab + ':' + s.section] = open;
      this.bldNavOpen = next;
    },

    bldSetNavTab(tab) {
      if (this.bldNavTab === tab) return;
      this.bldNavTab = tab;
      this.bldNav = tab === 'add' ? '__all' : '__profile';
    },

    bldNavSelect(key) {
      this.bldNav = key;
      document.querySelector('.bld-formats')?.scrollIntoView?.({ block: 'start', behavior: 'smooth' });
    },

    bldSearchQuery() { return (this.bldSearch || '').trim(); },

    bldMatch(cf) { return this.spMatchCF ? this.spMatchCF(cf, this.bldSearch) : (cf.name || '').toLowerCase().includes(this.bldSearchQuery().toLowerCase()); },

    // The groups shown in the content area for the sidebar choice, or every
    // group with a match while searching.
    bldViewGroups() {
      const groups = this.bldTabGroups();
      if (this.bldSearchQuery()) return groups.filter(g => (g.cfs || []).some(cf => this.bldMatch(cf)));
      if (this.bldNav === '__all') return groups;
      if (this.bldNav.startsWith('sec:')) return groups.filter(g => g.category === this.bldNav.slice(4));
      return groups.filter(g => g.key === this.bldNav);
    },

    bldShowProfileFormats() {
      if (this.bldNavTab !== 'profile') return false;
      if (this.bldSearchQuery()) return this.bldProfileFormats().some(cf => this.bldMatch(cf));
      return this.bldNav === '__profile' || this.bldNav === '__all';
    },

    // Matches on the other tab while searching, so a search on the wrong
    // tab says where to look.
    bldSearchElsewhere() {
      if (!this.bldSearchQuery()) return 0;
      const profileIds = new Set([
        ...this.bldProfileFormats().map(cf => cf.trashId),
        ...this.bldProfileTabGroups().flatMap(g => (g.cfs || []).map(cf => cf.trashId)),
      ]);
      const addIds = new Set(this.bldAddTabGroups().flatMap(g => (g.cfs || []).map(cf => cf.trashId)));
      const here = this.bldNavTab === 'add' ? addIds : profileIds;
      const there = this.bldNavTab === 'add' ? profileIds : addIds;
      let n = 0;
      for (const id of there) if (!here.has(id) && this.bldMatch(this.bldCF(id))) n++;
      return n;
    },

    // Switches a group in or out of the profile. Out keeps what it had, so
    // switching it back on this session brings the same formats and scores.
    bldSetGroupIncluded(groupId, on) {
      const p = this.bldProfile;
      if (!p) return;
      if (on) {
        const stash = this.bldGroupStash[groupId];
        if (stash) {
          const g = this.bldGroupIndex[groupId];
          const was = stash.group?.edited ? { default: !!stash.group.default, edited: true } : { default: !!g?.defaultEnabled };
          p.builder.groups = { ...p.builder.groups, [groupId]: { included: true, ...was } };
          // Only what is still free comes back: a format turned on or given
          // another place since then keeps that, a pick-one group with a
          // member on elsewhere gets none back, and a score that followed
          // the score set follows the current one.
          const pickOneTaken = g?.exclusive && (g.cfs || []).some(cf => this.bldOn(cf.trashId));
          const items = { ...p.formatItems }, roles = { ...p.builder.roles };
          for (const [id, st] of Object.entries(stash.items)) {
            const taken = roles[id] && !(roles[id].role === 'group' && roles[id].group === groupId);
            if (pickOneTaken || this.bldOn(id) || taken) continue;
            items[id] = st.custom ? st.score : this.bldSetScore(id);
            if (!roles[id]) roles[id] = stash.roles[id];
          }
          // Choices made for formats that were off come back too.
          for (const [id, r] of Object.entries(stash.roles)) {
            if (!stash.items[id] && !roles[id]) roles[id] = r;
          }
          p.formatItems = items;
          p.builder.roles = roles;
          const next = { ...this.bldGroupStash };
          delete next[groupId];
          this.bldGroupStash = next;
        } else {
          this.bldAddGroup(groupId);
        }
        this.bldSeenGroups = { ...this.bldSeenGroups, [groupId]: true };
        return;
      }
      const items = {}, roles = {};
      const listed = this.bldGroupIndex[groupId]?.cfs || [];
      for (const cf of [...listed, ...this._bldGroupExtras(groupId, listed)]) {
        const r = p.builder.roles[cf.trashId];
        if (r?.role !== 'group' || r.group !== groupId) continue;
        if (this.bldOn(cf.trashId)) {
          const score = p.formatItems[cf.trashId];
          items[cf.trashId] = { score, custom: score !== this.bldSetScore(cf.trashId) };
          roles[cf.trashId] = r;
        } else if (r.edited) {
          roles[cf.trashId] = r;
        }
      }
      this.bldGroupStash = { ...this.bldGroupStash, [groupId]: { items, roles, group: p.builder.groups[groupId] } };
      this.bldRemoveGroup(groupId);
    },

    // From the Add formats tab: the group goes into the profile and the
    // view follows it to the Profile tab.
    bldAddGroupFromTab(groupId) {
      this.bldSetGroupIncluded(groupId, true);
      this.bldNavTab = 'profile';
      this.bldNav = groupId;
    },

    bldGroupOptional(g) { return (g.cfs || []).filter(cf => !this.bldReq(cf, g.groupTrashId) && !this.bldDef(cf, g.groupTrashId)); },

    bldAllOptionalOn(g) { const o = this.bldGroupOptional(g); return o.length > 0 && o.every(cf => this.bldOn(cf.trashId)); },

    bldSetAllOptional(g, on) {
      for (const cf of this.bldGroupOptional(g)) {
        if (this.bldOn(cf.trashId) !== on) this.bldToggle(cf.trashId, g.groupTrashId);
      }
    },

    // A format row on the Add formats tab: on makes it one of the profile's
    // own formats.
    bldToggleAddTab(id, key = '') {
      if (this.bldOn(id)) { this.bldToggle(id); return; }
      if (!this.bldTrashMode()) { this.bldAddFormat(id); return; }
      // With the TRaSH-Guides fields on, say where it goes first.
      const gid = this.bldIncludedGroups()[0]?.groupTrashId || '';
      this.bldAddChoice = { key, id, where: 'profile', gid, role: 'optional' };
    },

    bldAddChoiceOpen(id, key) { return this.bldAddChoice.id === id && this.bldAddChoice.key === key; },

    bldAddChoiceCancel() { this.bldAddChoice = { key: '', id: '', where: 'profile', gid: '', role: 'required' }; },

    // Adds the format from the Add formats tab where the choice says: as one
    // of the profile's own formats, or in one of the profile's groups as
    // required, optional and on by default, or optional. It is on in this
    // profile either way.
    bldAddChoiceConfirm() {
      const c = this.bldAddChoice;
      const p = this.bldProfile;
      if (!p || !c.id) return;
      if (c.where === 'profile' || !c.gid) {
        this.bldAddFormat(c.id);
        this.bldAddChoiceCancel();
        return;
      }
      this.bldSetGroupRole(this.bldCF(c.id), c.gid, c.role);
      if (!this.bldOn(c.id)) this.bldToggle(c.id, c.gid);
      this.showToast(`${this.bldCF(c.id).name} added to ${this.bldGroupName(c.gid)}.`, 'success');
      this.bldAddChoiceCancel();
    },

    bldHasInfo(cf) {
      return !!cf.description || (!cf.isCustom && !cf._unknown && !!(this.trashCFGuideUrl?.(cf, this.bldApp) || this.trashCFJsonUrl?.(cf, this.bldApp)));
    },

    // Adds a group: its required formats and the ones on by default go on.
    bldAddGroup(groupId) {
      const g = this.bldGroupIndex[groupId];
      const p = this.bldProfile;
      if (!g || !p) return;
      p.builder.groups = { ...p.builder.groups, [groupId]: { included: true, default: !!g.defaultEnabled } };
      const picks = (g.cfs || []).filter(cf => this.bldReq(cf, groupId) || this.bldDef(cf, groupId));
      for (const cf of (g.exclusive ? picks.slice(0, 1) : picks)) {
        if (!this.bldOn(cf.trashId)) this.bldToggle(cf.trashId, groupId);
      }
    },

    bldRemoveGroup(groupId) {
      const p = this.bldProfile;
      const g = this.bldGroupIndex[groupId];
      if (!p) return;
      const items = { ...p.formatItems };
      const roles = { ...p.builder.roles };
      const listed = g?.cfs || [];
      for (const cf of [...listed, ...this._bldGroupExtras(groupId, listed)]) {
        const r = roles[cf.trashId];
        // Its place is the profile itself or another group: it stays.
        if (r?.role === 'formatItem' || (r?.group && r.group !== groupId)) continue;
        delete items[cf.trashId];
        if (roles[cf.trashId]?.group === groupId) delete roles[cf.trashId];
      }
      const groups = { ...p.builder.groups };
      delete groups[groupId];
      p.formatItems = items;
      p.builder.roles = roles;
      p.builder.groups = groups;
    },

    // Adds a format as one of the profile's own formats.
    bldAddFormat(id) {
      const p = this.bldProfile;
      if (!p) return;
      // An off format keeps the group role it had; added here it is one of
      // the profile's own formats.
      if (!this.bldOn(id) && p.builder.roles[id]?.role !== 'formatItem') {
        p.builder.roles = { ...p.builder.roles, [id]: { role: 'formatItem' } };
      }
      if (!this.bldOn(id)) this.bldToggle(id);
    },

    bldOnCount() { return this.bldProfile ? Object.keys(this.bldProfile.formatItems).length : 0; },

    // --- Settings and qualities ------------------------------------------------

    bldScoreSets() {
      const sets = new Set(['default', ...(this.bldCatalog?.scoreSets || [])]);
      if (this.bldProfile?.scoreSet) sets.add(this.bldProfile.scoreSet);
      return [...sets];
    },

    // A new score set: formats still on the old set's score follow to the
    // new set's score; scores you changed stay.
    bldChangeScoreSet(value) {
      const p = this.bldProfile;
      const next = value === 'default' ? '' : value;
      if (!p || next === p.scoreSet) return;
      const before = {};
      for (const id of Object.keys(p.formatItems)) before[id] = this.bldSetScore(id);
      p.scoreSet = next;
      const items = { ...p.formatItems };
      for (const id of Object.keys(items)) if (items[id] === before[id]) items[id] = this.bldSetScore(id);
      p.formatItems = items;
    },

    bldLanguages() {
      const inst = this.instancesOfType?.(this.bldApp)?.[0];
      if (inst && this.instanceLanguages?.[inst.id]) return this.instanceLanguages[inst.id];
      if (inst && this.instanceLanguages && !this.instanceLanguages[inst.id]) this.getLanguagesForInstance?.(inst.id);
      return [{ id: -1, name: 'Original' }, { id: 0, name: 'Any' }];
    },

    _bldEnsureQualityIds() {
      let changed = false;
      for (const it of this.pb.qualityItems || []) {
        if (!it._id) { it._id = ++this._qsIdCounter; changed = true; }
      }
      if (changed) this.pb.qualityItems = [...this.pb.qualityItems];
    },

    _bldQualities() {
      return (this.pb?.qualityItems || []).map(({ _id, ...rest }) => rest);
    },

    bldAllowedQualities() {
      return (this.pb?.qualityItems || []).filter(q => q.allowed).map(q => q.name);
    },

    async bldOpenQualityEditor() {
      this.qualityEditorTarget = 'builder';
      if (!(this.pb.qualityItems || []).length) await this._bldFillAllQualities();
      this._bldEnsureQualityIds();
      this.pb.qualityEditorOpen = true;
    },

    // A profile with no qualities yet gets every quality, none allowed, so
    // the editor has something to turn on: read from an instance of the
    // app when one answers, otherwise the app's standard list.
    async _bldFillAllQualities() {
      const app = this.bldApp;
      const inst = (this.instancesOfType?.(app) || []).find(i => this.instanceStatus?.[i.id] !== 'failed');
      if (inst) {
        try {
          const r = await fetch(`/api/instances/${encodeURIComponent(inst.id)}/quality-definitions`);
          if (r.ok) {
            const defs = await r.json();
            if (Array.isArray(defs) && defs.length && this.bldApp === app) {
              this.pb.qualityItems = defs.slice().reverse().map(d => ({ name: d.name, allowed: false }));
              return;
            }
          }
        } catch (_) { /* fall back to the standard list */ }
      }
      if (this.bldApp !== app) return;
      this.pb.qualityItems = (BLD_ALL_QUALITIES[app] || []).map(name => ({ name, allowed: false }));
    },

    bldApplyPreset(id) {
      const preset = this.bldPresets.find(p => p.id === id);
      if (!preset) return;
      const apply = () => {
        this.pb.qualityItems = clone(preset.items || []);
        this._bldEnsureQualityIds();
        this.bldProfile.cutoff = preset.cutoff;
      };
      if ((this.pb.qualityItems || []).length === 0) { apply(); return; }
      this.confirmModal = {
        show: true,
        title: 'Replace qualities?',
        message: `Replace this profile's qualities and cutoff with "${preset.name}"?`,
        confirmLabel: 'Replace',
        onConfirm: apply,
      };
    },

    // The cutoff must be an allowed quality; keep it one when qualities change.
    bldCheckCutoff() {
      const allowed = this.bldAllowedQualities();
      if (this.bldProfile && this.bldProfile.cutoff && !allowed.includes(this.bldProfile.cutoff)) {
        this.bldProfile.cutoff = allowed[0] || '';
      }
    },

    // Sync rules that use the stored profile; saving changes what they sync.
    bldRulesUsing() {
      if (!this.bldEditId) return 0;
      return (this.autoSyncRules || []).filter(r => r.importedProfileId === this.bldEditId).length;
    },

    bldStartedFromLabel() {
      const from = this.bldProfile?.builder?.startedFrom || '';
      const [kind, id] = [from.split(':')[0], from.slice(from.indexOf(':') + 1)];
      if (kind === 'trash') {
        const t = (this.trashProfiles?.[this.bldApp] || []).find(p => p.trashId === id);
        return 'TRaSH profile ' + (t?.name || id);
      }
      if (kind === 'rule') {
        const r = (typeof this.sandboxSyncRules === 'function' ? this.sandboxSyncRules(this.bldApp) : []).find(x => x.id === id);
        return 'sync rule ' + (r?.name || id);
      }
      if (kind === 'file') return 'a file';
      if (kind === 'arr') {
        const inst = (this.instances || []).find(i => i.id === id.split(':')[0]);
        return 'a profile in ' + (inst?.name || (this.bldApp === 'radarr' ? 'Radarr' : 'Sonarr'));
      }
      if (kind === 'imported') {
        if (id === this.bldEditId) return '';
        const p = (this.importedProfiles?.[this.bldApp] || []).find(x => x.id === id);
        return 'profile ' + (p?.name || id);
      }
      return '';
    },

    // --- TRaSH-Guides fields and roles (contributor switch) ---------------------
    //
    // Shown only with CLONARR_DEV_FEATURES=true and Settings > Show TRaSH
    // schema fields, the same switch the CF editor and CF Group Builder use.
    // Users see on/off and scores; these say how the profile sits in the guide.

    bldTrashMode() { return !!(this.config?.devFeatures && this.config?.trashSchemaFields); },

    bldGuide() { return this.bldProfile?.builder?.guide || {}; },

    // The profile's own trash_id: md5 of the app and the name, the same
    // convention as the CF Group Builder, so both tools make ids one way.
    _bldGuideIdFor(name) {
      const n = (name || '').trim();
      return n ? cfgbMD5(this.bldApp + ':' + n) : '';
    },

    // A profile that has its own trash_id keeps it when renamed (locked);
    // one without gets it from its name and follows the name.
    _bldInitGuide() {
      const b = this.bldProfile?.builder;
      if (!b) return;
      b.guide = b.guide || {};
      if (!this.bldTrashMode()) return;
      const g = b.guide;
      if (g.trashId) { if (g.idLocked === undefined) g.idLocked = true; }
      else { g.idLocked = false; g.trashId = this._bldGuideIdFor(this.bldProfile.name); }
    },

    bldNameChanged() {
      if (!this.bldTrashMode()) return;
      const g = this.bldProfile.builder.guide;
      if (g && !g.idLocked) g.trashId = this._bldGuideIdFor(this.bldProfile.name);
    },

    bldToggleIdLock() {
      const g = this.bldProfile.builder.guide;
      g.idLocked = !g.idLocked;
      if (!g.idLocked) g.trashId = this._bldGuideIdFor(this.bldProfile.name);
    },

    bldSetGuide(field, value) {
      const g = this.bldProfile.builder.guide;
      if (field === 'group') {
        const n = parseInt(value, 10);
        if (n) g.group = n; else delete g.group;
      } else if (field === 'visible') {
        if (value) g.visible = 'private'; else delete g.visible;
      } else if (field === 'trashId') {
        g.trashId = String(value || '').trim().toLowerCase();
      } else {
        const v = String(value || '');
        if (v.trim()) g[field] = v; else delete g[field];
      }
    },

    // The file name the guide would use, from the name, when none is set.
    bldAutoSlug() {
      return (this.bldProfile?.name || '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '');
    },

    // The guide profile this one can be an update of: the TRaSH profile it
    // was started from, or the one it is already an update of.
    bldUpdateBase() {
      const b = this.bldProfile?.builder;
      if (!b) return null;
      const id = b.updateOf || ((b.startedFrom || '').startsWith('trash:') ? b.startedFrom.slice(6) : '');
      if (!id) return null;
      const t = (this.trashProfiles?.[this.bldApp] || []).find(p => p.trashId === id);
      return { id, name: t?.name || id };
    },

    // An update keeps the guide profile's trash_id and file, so the export
    // gives changed versions of its files for a pull request.
    bldSetUpdateOf(on) {
      const b = this.bldProfile.builder;
      const base = this.bldUpdateBase();
      if (on && base) {
        b.updateOf = base.id;
        b.guide.trashId = base.id;
        b.guide.idLocked = true;
        delete b.guide.slug;
      } else {
        delete b.updateOf;
        b.guide.idLocked = false;
        b.guide.trashId = this._bldGuideIdFor(this.bldProfile.name);
      }
    },

    // Quality definitions (quality sizes) in the guide for this app.
    bldQualityDefs() { return this.getQualitySizes?.(this.bldApp) || []; },

    bldQualityDefId() { return Object.values(this.bldGuide().qualityDefinition || {})[0] || ''; },

    bldSetQualityDef(id) {
      const g = this.bldProfile.builder.guide;
      const qs = this.bldQualityDefs().find(q => q.trash_id === id);
      if (qs) g.qualityDefinition = { [qs.type]: qs.trash_id }; else delete g.qualityDefinition;
    },

    // How many guide profiles use a score set (default when empty).
    bldScoreSetUsers(set) {
      const name = set || 'default';
      const upd = this.bldProfile?.builder?.updateOf;
      return (this.trashProfiles?.[this.bldApp] || []).filter(p => (p.trashScoreSet || 'default') === name && p.trashId !== upd).length;
    },

    // The groups.json display groups the guide has for this app.
    bldDisplayGroups() {
      const names = new Set((this.trashProfiles?.[this.bldApp] || []).map(p => p.groupName).filter(n => n && n !== 'Other'));
      const cur = this.bldGuide().displayGroup;
      if (cur) names.add(cur);
      return [...names];
    },

    // The group this profile takes part in that has the format, if any: where
    // "To group" puts it. A group the profile is not in is added with Add group
    // first.
    bldCatalogGroupOf(id) {
      const groups = this.bldProfile?.builder?.groups || {};
      for (const [gid, g] of Object.entries(groups)) {
        if (!g.included) continue;
        if ((this.bldGroupIndex?.[gid]?.cfs || []).some(c => c.trashId === id)) return gid;
      }
      return '';
    },

    bldGroupName(groupId) {
      const g = this.bldGroupIndex?.[groupId];
      return g ? (g.shortName || g.name) : '';
    },

    // Makes a format one of the profile's own (formatItems) instead of a
    // member of its group in this profile.
    bldMoveToProfile(id) {
      const p = this.bldProfile;
      p.builder.roles = { ...p.builder.roles, [id]: { role: 'formatItem' } };
    },

    // Puts a profile format back in its guide group, with the group's
    // required / on-by-default flags for it.
    // A group that does not list the format gets it as required (so it stays
    // on wherever the group is on, as a profile format is), a change the
    // export writes into the group file.
    bldMoveToGroup(id, target = '') {
      const gid = target || this.bldCatalogGroupOf(id);
      const g = this.bldGroupIndex?.[gid];
      if (!g) return;
      const cf = (g.cfs || []).find(c => c.trashId === id);
      const p = this.bldProfile;
      p.builder.roles = {
        ...p.builder.roles,
        [id]: cf
          ? { role: 'group', group: gid, required: !!cf.required, default: !cf.required && !!cf.cfDefault }
          : { role: 'group', group: gid, required: true, default: false, edited: true },
      };
      if (this.bldOn(id) && !p.builder.groups[gid]) {
        p.builder.groups = { ...p.builder.groups, [gid]: { included: true, default: !!g.defaultEnabled } };
      }
    },

    // Opens a group in the CF Group Builder, where group content (formats,
    // required, on by default) is edited. The builder stays open on its tab.
    async bldEditGroupInCFGB(groupId, confirmed = false) {
      if (!confirmed && typeof this.cfgbIsDirty === 'function' && this.cfgbIsDirty()) {
        this.confirmModal = {
          show: true,
          title: 'Replace the group in the CF Group Builder?',
          message: 'The CF Group Builder has a group open. Opening this group replaces it, and changes not saved there are lost.',
          confirmLabel: 'Replace',
          onConfirm: () => this.bldEditGroupInCFGB(groupId, true),
        };
        return;
      }
      const app = this.bldApp;
      this.advancedTab = 'group-builder';
      location.hash = this.navHref('advanced', { appType: app, advancedTab: 'group-builder' });
      await this.$nextTick();
      await this.cfgbLoad(app);
      const saved = (this.cfgbSavedGroups || []).find(g => g.trash_id === groupId);
      if (saved && typeof this.cfgbLoadForEdit === 'function') { this.cfgbLoadForEdit(saved); return; }
      const g = (this.cfgbTrashCFGroups || []).find(x => x.trash_id === groupId);
      if (g) this.cfgbLoadFromTrash(g);
      else this.showToast('That group was not found in the CF Group Builder.', 'warning', 6000);
    },

    // --- Saving ----------------------------------------------------------------

    _bldPayload(name) {
      const p = clone(this.bldProfile);
      p.name = (name ?? p.name ?? '').trim();
      p.appType = this.bldApp;
      p.source = 'custom';
      p.qualities = this._bldQualities();
      // Names for every format that syncs, so the file and other pages can
      // show them without the guide data.
      const comments = {};
      for (const id of Object.keys(p.formatItems)) comments[id] = p.formatComments?.[id] || this.bldCF(id).name;
      p.formatComments = comments;
      // A profile format that is off is no longer part of the profile.
      const roles = {};
      for (const [id, r] of Object.entries(p.builder.roles || {})) {
        if (r.role === 'formatItem' && !(id in p.formatItems)) continue;
        roles[id] = r;
      }
      p.builder.roles = roles;
      if (p.builder.formatItemsOrder) {
        p.builder.formatItemsOrder = p.builder.formatItemsOrder.filter(id => roles[id]?.role === 'formatItem');
      }
      return p;
    },

    _bldCheck(p) {
      if (!p.name) return 'Give the profile a name.';
      if (Object.keys(p.formatItems).length === 0) return 'Turn on at least one format.';
      if (!p.qualities.some(q => q.allowed)) return 'Allow at least one quality (Edit qualities).';
      if (!p.cutoff || !p.qualities.some(q => q.allowed && q.name === p.cutoff)) return 'Pick a cutoff among the allowed qualities.';
      const g = p.builder?.guide;
      if (g?.trashId && !/^[0-9a-f]{32}$/.test(g.trashId)) return 'The trash_id must be 32 lowercase hex characters (0-9, a-f).';
      if (g?.group && (g.group < 1 || g.group > 99)) return 'The guide group number must be between 1 and 99.';
      if (g?.scoreSet && !/^[a-z0-9]+(-[a-z0-9]+)*$/.test(g.scoreSet)) return 'A score set name can only hold lowercase letters, digits and single hyphens.';
      if (g?.slug && !/^[a-z0-9]+(-[a-z0-9]+)*$/.test(g.slug)) return 'A file name can only hold lowercase letters, digits and single hyphens.';
      return '';
    },

    // Save: updates the stored profile, or saves a new one the first time.
    async bldSave() {
      if (!this.bldEditId) { this.bldOpenSaveAs(); return; }
      await this._bldWrite(this._bldPayload(), this.bldEditId);
    },

    bldOpenSaveAs() {
      const base = this.bldProfile?.name || '';
      this.bldSaveAs = { show: true, name: this.bldEditId ? base + ' (Copy)' : base, error: '' };
    },

    async bldSaveAsConfirm() {
      const name = (this.bldSaveAs.name || '').trim();
      const taken = (this.importedProfiles?.[this.bldApp] || []).some(p => p.name.toLowerCase() === name.toLowerCase());
      if (taken) { this.bldSaveAs.error = 'A profile with this name exists. Pick another name.'; return; }
      const p = this._bldPayload(name);
      delete p.id;
      if (this.bldEditId) p.builder.startedFrom = 'imported:' + this.bldEditId;
      // A copy is a profile of its own: never the guide id of what it came
      // from. The first save of an update keeps what it updates.
      if (this.bldEditId) delete p.builder.updateOf;
      const keepOwnId = !this.bldEditId && this.bldTrashMode() && p.builder.guide?.idLocked && p.builder.guide?.trashId;
      if (p.builder.guide && !keepOwnId) {
        delete p.builder.guide.trashId;
        delete p.builder.guide.idLocked;
        // With the TRaSH-Guides fields on, the new profile gets its own id.
        if (this.bldTrashMode()) p.builder.guide.trashId = this._bldGuideIdFor(name);
      }
      const ok = await this._bldWrite(p, '', msg => { this.bldSaveAs.error = msg; });
      if (ok) this.bldSaveAs.show = false;
    },

    async _bldWrite(p, id, onError) {
      const problem = this._bldCheck(p);
      const fail = msg => { if (onError) onError(msg); else this.showToast(msg, 'error', 8000); return false; };
      if (problem) return fail(problem);
      this.bldSaving = true;
      try {
        const r = await fetch(id ? `/api/custom-profiles/${id}` : '/api/custom-profiles', {
          method: id ? 'PUT' : 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(p),
        });
        const data = await r.json().catch(() => ({}));
        if (!r.ok) return fail(data.error || 'Save failed.');
        this.bldEditId = data.id;
        this.bldProfile.id = data.id;
        this.bldProfile.name = data.name;
        this.bldProfile.builder = data.builder || this.bldProfile.builder;
        this.bldProfile.builder.roles = this.bldProfile.builder.roles || {};
        this.bldProfile.builder.groups = this.bldProfile.builder.groups || {};
        this.bldBaseline = this._bldSnapshot();
        await this.loadImportedProfiles(this.bldApp);
        this.showToast(`Saved "${data.name}".`, 'success');
        return true;
      } catch (e) {
        return fail('Save failed: ' + e.message);
      } finally {
        this.bldSaving = false;
      }
    },

    // --- Export for TRaSH-Guides (contributor switch) ----------------------

    async bldTrashExport() {
      if (!this.bldEditId) { this.bldOpenSaveAs(); this.showToast('Save the profile first, then export it.', 'info'); return; }
      if (this.bldDirty() && !(await this._bldWrite(this._bldPayload(), this.bldEditId))) return;
      this.bldExport = { show: true, loading: true, data: null, error: '', open: {}, confirmed: false, downloading: false, placements: {}, prTitle: '', titleEdited: false, purpose: '' };
      await this._bldExportFetch();
    },

    async _bldExportFetch() {
      const ex = this.bldExport;
      ex.loading = true;
      ex.error = '';
      try {
        const r = await fetch(`/api/builder/${this.bldApp}/trash-export`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ id: this.bldEditId, placements: ex.placements }),
        });
        const data = await r.json().catch(() => ({}));
        if (!r.ok) { ex.error = data.error || 'Export failed.'; return; }
        ex.data = data;
        if (!ex.titleEdited) ex.prTitle = data.prTitle || '';
      } catch (e) {
        ex.error = 'Export failed: ' + e.message;
      } finally {
        ex.loading = false;
      }
    },

    // A new entry placed elsewhere in a hand-ordered list: make the files again.
    async bldExportPlace(id, key) {
      this.bldExport.placements = { ...this.bldExport.placements, [id]: key };
      await this._bldExportFetch();
    },

    bldExportPlaceLabel(pl) {
      const o = (pl.options || []).find(o => o.key === pl.after);
      return o ? o.label : '';
    },

    // The pull request text, in the layout of the guide's pull request
    // template, with the list of changes as the approach.
    bldExportPRBody() {
      const d = this.bldExport.data;
      if (!d) return '';
      const purpose = (this.bldExport.purpose || '').trim() || '<!-- Please provide a detailed description of why you created this pull request. -->';
      const changes = (d.changes || []).map(c => '- ' + c).join('\n') || '- No changes.';
      const made = d.commit ? `\n\nMade with the Clonarr Profile Builder from TRaSH-Guides data at commit ${d.commit.slice(0, 12)}.` : '';
      return [
        '# Pull Request',
        '',
        '## Purpose',
        '',
        purpose,
        '',
        '## Approach',
        '',
        changes + made,
        '',
        '## Open Questions and Pre-Merge TODOs',
        '',
        '<!-- - [ ] Use GitHub checklists. When solved, check the box and explain the answer. -->',
        '',
        '## Requirements',
        '',
        '- [ ] These changes meet the standards for [contributing](https://github.com/TRaSH-Guides/Guides/blob/master/CONTRIBUTING.md).',
        '- [ ] I have read the [code of conduct](https://github.com/TRaSH-Guides/Guides/blob/master/.github/CODE_OF_CONDUCT.md).',
        '',
        '## AI disclosure',
        '',
        '- [ ] This pull request was created with AI assistance.',
        '',
      ].join('\n');
    },

    // The guide's pull request title check: feat|fix|chore(<area>): <text>.
    bldExportTitleOk() {
      return /^(feat|fix|chore)\(((radarr|sonarr|starr)(-(german|french|anime))?|guide(-sync)?)\):\s.+$/.test(this.bldExport.prTitle || '');
    },

    async bldExportCopyText(text, what) {
      if (await copyToClipboard(text)) this.showToast('Copied ' + what + '.', 'success');
      else this.showToast('Copy failed. Select the text and copy it by hand.', 'error', 8000);
    },

    bldExportIssues(level) { return (this.bldExport.data?.issues || []).filter(i => i.level === level); },

    bldExportBlocked() {
      const d = this.bldExport.data;
      if (!d || !d.files?.length) return true;
      if (this.bldExportIssues('error').length) return true;
      return this.bldExportIssues('confirm').length > 0 && !this.bldExport.confirmed;
    },

    bldExportToggle(path) { this.bldExport.open = { ...this.bldExport.open, [path]: !this.bldExport.open[path] }; },

    async bldExportCopy(f) {
      if (await copyToClipboard(f.content)) this.showToast('Copied ' + f.path.split('/').pop() + '.', 'success');
      else this.showToast('Copy failed. Select the text and copy it by hand.', 'error', 8000);
    },

    async bldExportDownload() {
      if (this.bldExportBlocked()) return;
      this.bldExport.downloading = true;
      try {
        const r = await fetch(`/api/builder/${this.bldApp}/trash-export?zip=1`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ id: this.bldEditId, placements: this.bldExport.placements }),
        });
        if (!r.ok) {
          const data = await r.json().catch(() => ({}));
          this.showToast(data.error || 'Download failed.', 'error', 8000);
          return;
        }
        const blob = await r.blob();
        const name = (r.headers.get('Content-Disposition') || '').match(/filename="([^"]+)"/)?.[1] || 'trash-guides.zip';
        const a = document.createElement('a');
        a.href = URL.createObjectURL(blob);
        a.download = name;
        document.body.appendChild(a);
        a.click();
        a.remove();
        setTimeout(() => URL.revokeObjectURL(a.href), 1000);
      } catch (e) {
        this.showToast('Download failed: ' + e.message, 'error', 8000);
      } finally {
        this.bldExport.downloading = false;
      }
    },

    // Saves, then opens the Scoring Sandbox on the saved profile.
    async bldTestInSandbox() {
      if (!this.bldEditId || this.bldDirty()) {
        if (!this.bldEditId) { this.bldOpenSaveAs(); this.showToast('Save the profile first, then test it.', 'info'); return; }
        if (!(await this._bldWrite(this._bldPayload(), this.bldEditId))) return;
      }
      const app = this.bldApp, key = 'imported:' + this.bldEditId;
      this.closeBuilder(true);
      try { localStorage.setItem('clonarr-sandbox-profile-' + app, key); } catch (_) {}
      this.advancedTab = 'scoring';
      location.hash = this.navHref('advanced', { appType: app, advancedTab: 'scoring' });
      const sb = this.sandbox?.[app];
      if (sb) {
        sb.profileKey = key;
        this.changeSandboxProfile?.(app);
      }
    },
  },
};
