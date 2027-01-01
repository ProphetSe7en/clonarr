// Portable sync-rule import/export. Distinct from import-export.js (which is the
// Profile Builder's TRaSH-JSON / Recyclarr export). This exports a single sync
// rule as a self-contained clonarr file that re-imports 1:1 into another Clonarr.
// Backend: internal/core/rule_export.go + internal/api/rule_portability.go.

import { fileKindNotice } from '../utils/file-kind.js';
import { downloadFileName } from '../utils/file-name.js';

export default {
  state: {
    showExportRuleModal: false,
    exportRuleContent: '',   // pretty-printed JSON shown in the modal
    exportRuleName: '',      // profile name in Arr (else the base profile's), used for the download filename
    exportRuleCopied: false,
    // Import
    showImportRuleModal: false,
    importRuleText: '',          // pasted or uploaded JSON
    importRuleError: '',         // validation/server error shown in the modal
    importRuleCollisions: [],    // [{name, usedByRules}] awaiting resolution
    importRuleResolutions: {},   // lower(name) -> 'skip'|'rename'|'replace'
    importRuleBusy: false,
  },
  methods: {
    // Fetch a rule's portable export and show it in the modal (copy / download).
    async exportRule(rule) {
      if (!rule?.id) return;
      try {
        const r = await fetch(`/api/auto-sync/rules/${rule.id}/export`);
        if (!r.ok) {
          const e = await r.json().catch(() => ({}));
          this.showToast(e.error || 'Could not export this rule.', 'error', 6000);
          return;
        }
        const data = await r.json();
        this.exportRuleContent = JSON.stringify(data, null, 2);
        this.exportRuleName = data?.profileName || data?.baseProfile?.name || data?.app || 'rule';
        this.exportRuleCopied = false;
        this.showExportRuleModal = true;
      } catch (e) {
        this.showToast('Export error: ' + e.message, 'error', 6000);
      }
    },

    closeExportRuleModal() {
      this.showExportRuleModal = false;
    },

    // Download the shown export as a .json file, named after the profile as
    // it is written in Radarr or Sonarr (else the base profile).
    downloadRuleExport() {
      const blob = new Blob([this.exportRuleContent], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = downloadFileName(this.exportRuleName, 'sync-rule');
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    },

    // --- Import ---------------------------------------------------------------

    openImportRuleModal() {
      this.importRuleText = '';
      this.importRuleError = '';
      this.importRuleCollisions = [];
      this.importRuleResolutions = {};
      this.importRuleBusy = false;
      this.showImportRuleModal = true;
    },

    closeImportRuleModal() {
      this.showImportRuleModal = false;
    },

    // Set the same collision choice ('skip'|'rename'|'replace') for every
    // colliding custom CF at once. Replacing the object keeps Alpine reactive so
    // the per-CF radios (bound with :checked) update to match.
    applyAllImportResolutions(choice) {
      const map = {};
      for (const c of this.importRuleCollisions) map[c.name.toLowerCase()] = choice;
      this.importRuleResolutions = map;
    },

    // Read an uploaded .json file into the paste box.
    onImportFileChange(event) {
      const file = event.target.files && event.target.files[0];
      if (!file) return;
      const reader = new FileReader();
      reader.onload = () => { this.importRuleText = String(reader.result || ''); this.importRuleError = ''; };
      reader.onerror = () => { this.importRuleError = 'Could not read that file.'; };
      reader.readAsText(file);
      event.target.value = ''; // allow re-selecting the same file
    },

    // Validate + recreate custom CFs server-side, then load the result into the
    // editor. A 409 means custom CF name collisions need a choice first.
    async submitImportRule() {
      this.importRuleError = '';
      const text = (this.importRuleText || '').trim();
      if (!text) { this.importRuleError = 'Paste or upload a Clonarr export file first.'; return; }
      const wrong = fileKindNotice(text, ['rule']);
      if (wrong) { this.importRuleError = wrong.message; return; }
      this.importRuleBusy = true;
      try {
        const r = await fetch('/api/auto-sync/rules/import', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ content: text, app: this.activeAppType, resolutions: this.importRuleResolutions }),
        });
        if (r.status === 409) {
          const d = await r.json().catch(() => ({}));
          this.importRuleCollisions = d.collisions || [];
          this.importRuleError = 'Some custom formats already exist. Choose what to do with each, then Import again.';
          return;
        }
        if (!r.ok) {
          const d = await r.json().catch(() => ({}));
          this.importRuleError = d.error || 'Import failed.';
          return;
        }
        const d = await r.json();
        this.showImportRuleModal = false;
        if (d.importedProfile) { await this.loadSharedProfileIntoEditor(d); return; }
        await this.loadImportedRuleIntoEditor(d.export, d.baseProfileFound);
      } catch (e) {
        this.importRuleError = 'Import error: ' + e.message;
      } finally {
        this.importRuleBusy = false;
      }
    },

    // A file shared from the Scoring Sandbox whose TRaSH base is missing here,
    // or that is not built on a TRaSH profile, was saved as an imported
    // profile: open it in the editor, where Create New makes it a profile in
    // Radarr or Sonarr.
    async loadSharedProfileIntoEditor(d) {
      const prof = d.importedProfile;
      const app = prof.appType;
      if (this.instancesOfType(app).length === 0) { this.showToast(`Saved ${prof.name} as an imported profile. Add a ${app} instance to sync it.`, 'info', 9000); return; }
      await this.loadImportedProfiles(app);
      await this.openImportedProfileDetail(app, prof);
      // Apply & Sync may then put it on a profile that already exists in Arr.
      if (this.profileDetail) this.profileDetail._fromImport = true;
      // Bring the rule's notes along; they are saved with the new rule.
      const notes = d.export?.rule?.description || '';
      if (this.profileDetail && notes.trim()) {
        this.pdDescription = notes;
        this.pdNotesExpanded = true;
      }
      const base = d.export?.baseProfile || {};
      const why = base.trashId
        ? `The TRaSH profile it is built on (${base.name || base.trashId}) is not in your TRaSH-Guides data, so it`
        : 'It is not built on a TRaSH profile, so it';
      const dropped = (d.dropped || []).length
        ? ` Left out, not known here: ${d.dropped.slice(0, 10).join(', ')}${d.dropped.length > 10 ? ` and ${d.dropped.length - 10} more` : ''}.`
        : '';
      this.showToast(`${why} was saved as the imported profile ${prof.name}, with the shared scores. It does not follow guide updates. Use Create New to make it a profile in ${app === 'sonarr' ? 'Sonarr' : 'Radarr'}.${dropped}`, 'success', 14000);
    },

    // Open the profile editor pre-filled from a validated import. Reuses the
    // same applyRuleStateToEditor hook the Compare and edit-rule flows use:
    // open the base profile fresh, then layer the imported overrides on top
    // with arrProfileId 0 (a new, unlocked profile -> Create New / Apply & Sync).
    async loadImportedRuleIntoEditor(exp, baseFound) {
      const app = exp?.app;
      const insts = this.instancesOfType(app);
      if (insts.length === 0) { this.showToast(`Add a ${app} instance first to import this rule.`, 'error', 7000); return; }
      if (!baseFound || !exp.baseProfile?.trashId) {
        this.showToast('The base profile this rule is built on is not available here. Pull TRaSH-Guides data, then try again.', 'error', 8000);
        return;
      }
      const profile = (this.trashProfiles[app] || []).find(p => p.trashId === exp.baseProfile.trashId);
      if (!profile) { this.showToast('Base profile not found in TRaSH data.', 'error', 7000); return; }

      await this.openProfileDetail(insts[0], profile, false);
      if (!this.profileDetail?.detail) { this.showToast('Could not open the editor.', 'error', 6000); return; }
      // Apply & Sync may then put it on a profile that already exists in Arr.
      this.profileDetail._fromImport = true;
      // Create New offers the name the profile had where it was exported.
      this.profileDetail._importName = (exp.profileName || '').trim();

      const ru = exp.rule || {};
      this.applyRuleStateToEditor({
        instanceId: insts[0].id,
        arrProfileId: 0, // new profile, unlocked
        selectedCFs: ru.selectedCFs || [],
        excludedCFs: ru.excludedCFs || [],
        scoreOverrides: ru.scoreOverrides || {},
        qualityStructure: ru.qualityStructure || [],
        qualityOverrides: ru.qualityOverrides || {},
        overrides: ru.overrides || null,
        description: ru.description || '',
        // A guide: source travels as-is, since a trash_id means the same set
        // everywhere. A custom: source is rewritten by the import endpoint to
        // the local id of the bundled set, matching an existing set by name or
        // storing it, the same as a bundled custom format. A custom: source
        // still here means the file predates that bundling, and carrying the
        // other install's id would resolve to nothing and write no sizes while
        // looking like a choice the importer made.
        qualitySizeSource: (ru.qualitySizeSource || '').startsWith('custom:') && !(exp.qualitySizeSets || []).length
          ? 'off'
          : (ru.qualitySizeSource || ''),
        qualitySizeOverrides: ru.qualitySizeOverrides || {},
      }, this.profileDetail.detail);
      // applyRuleStateToEditor turns Customize on by itself when the import
      // carries TRaSH formats from outside the base profile, or excluded
      // formats. Scores and bundled custom formats need it off, so don't
      // force it on here - that would greet the importer with the whole
      // TRaSH catalogue expanded.
      if ((ru.qualitySizeSource || '').startsWith('custom:') && !(exp.qualitySizeSets || []).length) {
        this.showToast(
          'This file was exported before quality-size sets travelled with a rule, so Quality size is set to Off here. Your own per-quality values came across. Pick a set or save your own.',
          'info', 11000);
      }
      this.showToast('Imported. Review the settings, then Apply & Sync to name and create the rule.', 'success', 7000);
    },
  },
};
