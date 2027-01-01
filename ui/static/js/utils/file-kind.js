// Recognise which kind of file a pasted or uploaded text is, so every import
// dialog can tell a file that belongs somewhere else from a broken one and
// point to the place that takes it. Pure functions, no Alpine state.

// Where each kind is imported. `target` names the dialog that takes it (see
// openFileHome in features/file-routing.js); no target means Clonarr has no
// file import for it and `note` says what to do instead.
export const FILE_KINDS = {
  'rule': {
    label: 'a Clonarr sync rule',
    where: 'Profiles > Import rule',
    target: 'rule',
  },
  'sandbox-config': {
    label: 'a Scoring Sandbox score config',
    where: 'Advanced > Scoring Sandbox > Share / Load for testing',
    target: 'sandbox',
  },
  'trash-profile': {
    label: 'a TRaSH-Guides quality profile',
    where: 'Advanced > Profile Builder > Import',
    target: 'profile',
  },
  'clonarr-profile': {
    label: 'a profile exported from the Clonarr Profile Builder',
    where: 'Advanced > Profile Builder > Import',
    target: 'profile',
  },
  'recyclarr': {
    label: 'a Recyclarr config',
    where: 'Advanced > Profile Builder > Import',
    target: 'profile',
  },
  'cf': {
    label: 'a custom format',
    where: 'Custom Formats > Import > From JSON',
    target: 'cf',
  },
  'cf-group': {
    label: 'a TRaSH-Guides cf-group',
    note: 'Clonarr does not import cf-group files. Its groups come from the TRaSH-Guides data, and the CF Group Builder under Advanced makes new ones.',
  },
  'backup': {
    label: 'a Clonarr backup',
    where: 'Tools > Maintenance > Backup & Restore',
    target: 'backup',
    note: 'Use Upload there to restore it.',
  },
  'arr-profile': {
    label: 'a quality profile as Radarr or Sonarr store it',
    note: 'Clonarr reads these from the instance, not from a file: use Profiles > Compare and adopt.',
  },
  'invalid-json': {
    label: 'JSON that cannot be read',
    note: 'Part of it may be missing. Copy or download it again.',
  },
  'unknown': {
    label: 'a file Clonarr does not recognise',
    note: 'Clonarr imports sync rules, score configs, quality profiles (TRaSH-Guides or Profile Builder), Recyclarr configs, custom formats and Clonarr backups.',
  },
};

const isObj = v => v !== null && typeof v === 'object' && !Array.isArray(v);
const appOf = v => (v === 'radarr' || v === 'sonarr') ? v : '';

function kindOfObject(o) {
  if (o._clonarrBackup === true) {
    return { kind: 'backup', app: appOf(o.target?.type), name: o.target?.instanceName || '' };
  }
  if (o.clonarrExport === 'sync-rule' || (typeof o.app === 'string' && isObj(o.baseProfile) && isObj(o.rule))) {
    return { kind: 'rule', app: appOf(o.app), name: o.profile?.name || o.baseProfile?.name || '' };
  }
  if (o.clonarrScoreConfig != null && Array.isArray(o.cfs)) {
    return { kind: 'sandbox-config', app: appOf(o.appType), name: '' };
  }
  if (o.trash_id && Array.isArray(o.custom_formats) && isObj(o.quality_profiles)) {
    return { kind: 'cf-group', app: '', name: o.name || '' };
  }
  if (Array.isArray(o.specifications)) {
    return { kind: 'cf', app: '', name: o.name || '' };
  }
  if (o.trash_id && (isObj(o.formatItems) || Array.isArray(o.items))) {
    return { kind: 'trash-profile', app: '', name: o.name || '' };
  }
  if (o.id != null && typeof o.appType === 'string' && (isObj(o.formatItems) || o.formatItems == null)) {
    return { kind: 'clonarr-profile', app: appOf(o.appType), name: o.name || '' };
  }
  if (Array.isArray(o.formatItems) && Array.isArray(o.items)) {
    return { kind: 'arr-profile', app: '', name: o.name || '' };
  }
  return { kind: 'unknown', app: '', name: '' };
}

// detectFileKind returns {kind, app, name} for a text. app is 'radarr',
// 'sonarr' or '' when the file does not say. Empty text gives kind ''.
export function detectFileKind(text) {
  const t = String(text || '').replace(/^﻿/, '').trim();
  if (!t) return { kind: '', app: '', name: '' };
  if (t[0] === '{' || t[0] === '[') {
    let v;
    try { v = JSON.parse(t); } catch (_) { return { kind: 'invalid-json', app: '', name: '' }; }
    if (Array.isArray(v)) {
      if (v.length === 0) return { kind: 'unknown', app: '', name: '' };
      const kinds = v.map(x => isObj(x) ? kindOfObject(x) : { kind: 'unknown', app: '', name: '' });
      const first = kinds[0];
      if (kinds.every(k => k.kind === first.kind) && (first.kind === 'cf' || first.kind === 'arr-profile')) {
        return { kind: first.kind, app: '', name: v.length === 1 ? first.name : `${v.length} items` };
      }
      return { kind: 'unknown', app: '', name: '' };
    }
    return isObj(v) ? kindOfObject(v) : { kind: 'unknown', app: '', name: '' };
  }
  // Not JSON: a Recyclarr config is YAML. Its top-level keys are radarr /
  // sonarr or instance names of the user's own choosing, so look for the keys
  // that sit under them (at any depth) instead. The backend parser decides
  // the rest.
  if (/^\s*(radarr|sonarr|quality_profiles|custom_formats|include|base_url)\s*:/m.test(t)) {
    const r = /^radarr\S*\s*:/m.test(t), so = /^sonarr\S*\s*:/m.test(t);
    return { kind: 'recyclarr', app: r && !so ? 'radarr' : so && !r ? 'sonarr' : '', name: '' };
  }
  return { kind: 'unknown', app: '', name: '' };
}

// fileKindNotice says what is wrong when text is not one of the kinds a
// dialog accepts, or returns null when it is (or when there is no text).
// The result: {kind, app, label, where, target, note, message}.
export function fileKindNotice(text, accepts) {
  const d = detectFileKind(text);
  if (!d.kind || accepts.includes(d.kind)) return null;
  const k = FILE_KINDS[d.kind] || FILE_KINDS.unknown;
  const named = d.name ? ` (${d.name})` : '';
  let message = `This is ${k.label}${named}.`;
  if (k.target) message += ` It is imported in ${k.where}.`;
  if (k.note) message += ` ${k.note}`;
  return { ...d, label: k.label, where: k.where || '', target: k.target || '', note: k.note || '', message };
}
