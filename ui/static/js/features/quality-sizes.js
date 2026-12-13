// Radarr/Sonarr report a max/preferred size set to Unlimited as null and omit
// the field from the response entirely. null therefore means "Unlimited",
// never 0 and never "unset". Mirror of QualitySizeLimitsFor in
// internal/arr/arr.go; keep both in sync. min has no Unlimited end, so its
// limit is 0.
const QS_LIMITS = {
  radarr: { min: 0, preferred: 1999, max: 2000 },
  sonarr: { min: 0, preferred: 995, max: 1000 },
};

const QS_FIELDS = { min: 'minSize', preferred: 'preferredSize', max: 'maxSize' };

export default {
  state: {},
  methods: {
    async loadQualitySizes(appType) {
      try {
        const r = await fetch(`/api/trash/${appType}/quality-sizes`);
        if (r.ok) {
          const data = await r.json();
          // Sort: movie first, then sqp variants, then anime
          const order = { movie: 0, series: 0, 'sqp-streaming': 1, 'sqp-uhd': 2, anime: 3 };
          data.sort((a, b) => (order[a.type] ?? 99) - (order[b.type] ?? 99));
          this.qualitySizesPerApp = { ...this.qualitySizesPerApp, [appType]: data };
        }
      } catch (e) { /* ignore */ }
    },

    getQualitySizes(appType) {
      return this.qualitySizesPerApp[appType] || [];
    },


    getSelectedQS(appType) {
      const all = this.getQualitySizes(appType);
      const idx = this.selectedQSType[appType] || 0;
      return all[idx]?.qualities || [];
    },

    qsBarStyle(qs, appType) {
      const allQs = this.getSelectedQS(appType || this.activeAppType);
      const maxMin = Math.max(...allQs.map(q => q.min), 1);
      const pct = Math.min(100, (qs.min / maxMin) * 100);
      return `width:${Math.max(2, pct)}%`;
    },

    // --- Quality Size Sync ---

    async loadInstanceQS(appType, instanceId) {
      if (!instanceId) {
        this.qsPerProfileSizes = { ...this.qsPerProfileSizes, [appType]: false };
        this.qsInstanceDefs = { ...this.qsInstanceDefs, [appType]: null };
        this.qsOverrides = { ...this.qsOverrides, [appType]: {} };
        this.qsAutoSync = { ...this.qsAutoSync, [appType]: { enabled: false, type: '' } };
        return;
      }
      const pick = this.mediaPick(appType);
      try {
        const [defsR, overR, asR] = await Promise.all([
          fetch(`/api/instances/${instanceId}/quality-sizes`),
          fetch(`/api/instances/${instanceId}/quality-sizes/overrides`),
          fetch(`/api/instances/${instanceId}/quality-sizes/auto-sync`)
        ]);
        const [d, over, as] = await Promise.all([defsR, overR, asR].map(r => r.ok ? r.json() : null));
        if (this.mediaInstanceId[appType] !== instanceId || this.mediaPick(appType) !== pick) return; // another instance was picked
        if (defsR.ok) {
          // The endpoint reports where this instance keeps its sizes: on the
          // quality profiles, or in the one shared list this tab edits.
          this.qsInstanceDefs = { ...this.qsInstanceDefs, [appType]: d.definitions || [] };
          this.qsPerProfileSizes = { ...this.qsPerProfileSizes, [appType]: !!d.perProfileSizes };
        }
        if (overR.ok) {
          this.qsOverrides = { ...this.qsOverrides, [appType]: over };
        }
        if (asR.ok) {
          this.qsAutoSync = { ...this.qsAutoSync, [appType]: as };
          // Auto-select the type tab that matches the configured auto-sync type
          if (as.enabled && as.type) {
            const allQS = this.getQualitySizes(appType);
            const idx = allQS.findIndex(q => q.type === as.type);
            if (idx >= 0 && this.selectedQSType[appType] === undefined) {
              this.selectedQSType = { ...this.selectedQSType, [appType]: idx };
            }
          }
        }
      } catch (e) { console.error('loadInstanceQS:', e); }
    },

    _findInstanceDef(appType, qualityName) {
      const defs = this.qsInstanceDefs[appType];
      if (!defs) return null;
      return defs.find(d => d.quality?.name === qualityName || d.title === qualityName) || null;
    },

    _qsLimits(appType) {
      return QS_LIMITS[appType] || QS_LIMITS.radarr;
    },

    // Renders a size the way the *arr UI does: the limit reads as Unlimited.
    // Used for both the TRaSH columns and the instance columns so a matching
    // row does not show "1999.0" next to an unlimited instance value.
    qsFmtVal(appType, field, value) {
      const limit = this._qsLimits(appType)[field];
      if (value == null) return field === 'min' ? '0.0' : '∞';
      if (field !== 'min' && value >= limit) return '∞';
      return value.toFixed(1);
    },

    getInstanceQSVal(appType, qualityName, field) {
      const def = this._findInstanceDef(appType, qualityName);
      if (!def) return '-';
      return this.qsFmtVal(appType, field, def[QS_FIELDS[field]]);
    },

    qsCellStyle(appType, trashQS, field) {
      const def = this._findInstanceDef(appType, trashQS.quality);
      if (!def) return 'color:var(--text-muted)';
      const current = this._defFieldVal(appType, def, field);
      const target = this._qsTargetVal(appType, trashQS, field);
      if (Math.abs(current - target) < 0.05) return 'color:var(--accent-green)'; // match
      return 'color:var(--accent-orange)'; // diff
    },

    _qsTargetVal(appType, trashQS, field) {
      const overrides = this.qsOverrides[appType] || {};
      const ov = overrides[trashQS.quality];
      if (ov) return ov[field];
      return trashQS[field];
    },

    // Effective instance value for comparison: a null size is at its limit
    // ("Unlimited"), so it must resolve to the limit and not to 0.
    _defFieldVal(appType, def, field) {
      return def[QS_FIELDS[field]] ?? this._qsLimits(appType)[field];
    },

    qsRowStyle(appType, qs) {
      if (!this.mediaInstanceId[appType]) return '';
      const def = this._findInstanceDef(appType, qs.quality);
      if (!def) return '';
      const allMatch = ['min', 'preferred', 'max'].every(f =>
        Math.abs(this._defFieldVal(appType, def, f) - this._qsTargetVal(appType, qs, f)) < 0.05
      );
      return allMatch ? '' : 'background:var(--bg-elevated)';
    },

    isQSCustom(appType, qualityName) {
      const overrides = this.qsOverrides[appType] || {};
      return !!overrides[qualityName];
    },

    toggleQSMode(appType, qualityName) {
      const overrides = { ...(this.qsOverrides[appType] || {}) };
      if (overrides[qualityName]) {
        delete overrides[qualityName];
      } else {
        // Default to the current instance values. _defFieldVal resolves a null
        // size to its limit, so switching an Unlimited quality to Custom
        // prefills the limit instead of 0.
        const def = this._findInstanceDef(appType, qualityName);
        const trashQS = this.getSelectedQS(appType).find(q => q.quality === qualityName);
        if (def) {
          overrides[qualityName] = {
            min: this._defFieldVal(appType, def, 'min'),
            preferred: this._defFieldVal(appType, def, 'preferred'),
            max: this._defFieldVal(appType, def, 'max')
          };
        } else if (trashQS) {
          overrides[qualityName] = { min: trashQS.min, preferred: trashQS.preferred, max: trashQS.max };
        }
      }
      this.qsOverrides = { ...this.qsOverrides, [appType]: overrides };
      this._saveQSOverrides(appType);
    },

    getQSOverrideVal(appType, qualityName, field, fallback) {
      const overrides = this.qsOverrides[appType] || {};
      const ov = overrides[qualityName];
      return ov ? ov[field] : fallback;
    },

    setQSOverrideVal(appType, qualityName, field, value) {
      const overrides = { ...(this.qsOverrides[appType] || {}) };
      if (!overrides[qualityName]) return;
      overrides[qualityName] = { ...overrides[qualityName], [field]: value };
      this.qsOverrides = { ...this.qsOverrides, [appType]: overrides };
      this._saveQSOverrides(appType);
    },

    async _saveQSOverrides(appType) {
      const instanceId = this.mediaInstanceId[appType];
      if (!instanceId) return;
      try {
        await fetch(`/api/instances/${instanceId}/quality-sizes/overrides`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(this.qsOverrides[appType] || {})
        });
      } catch (e) { console.error('saveQSOverrides:', e); }
    },

    // True when this instance keeps quality sizes on its quality profiles, so
    // this whole tab describes a list it does not read. Set from the
    // definitions response in loadInstanceQS.
    qsPerProfile(appType) {
      return !!(this.qsPerProfileSizes || {})[appType];
    },

    // Should the instance-side columns render? Only when an instance is
    // selected AND its sizes actually live in the shared list. On the versions
    // that keep them per profile every one of those cells would read 0.0 or
    // unlimited, because the fields are absent there, and every row would be
    // painted as differing from TRaSH for no reason.
    qsShowInstanceCols(appType) {
      return !!this.mediaInstanceId[appType] && !this.qsPerProfile(appType);
    },

    async toggleQSAutoSync(appType, enabled, inputEl) {
      const instanceId = this.mediaInstanceId[appType];
      if (!instanceId) return;

      if (enabled) {
        const syncCount = this.qsChangeCount(appType);
        const inst = this.instancesOfType(appType).find(i => i.id === instanceId);
        const instName = inst?.name || 'instance';
        const msg = syncCount > 0
          ? `${syncCount} Auto-mode qualities on ${instName} will be updated to TRaSH values immediately.\n\nCustom-mode qualities will not be changed.\nFuture TRaSH pulls will also sync automatically.\n\nMake sure you have set the correct mode (Auto/Custom) per quality before enabling.`
          : `All Auto-mode values on ${instName} currently match TRaSH.\n\nFuture TRaSH pulls will sync automatically.\nCustom-mode qualities will not be changed.`;

        // Show custom confirm modal
        if (inputEl) inputEl.checked = false; // revert until confirmed
        this.confirmModal = {
          show: true,
          title: 'Enable Auto-sync',
          message: msg,
          confirmLabel: syncCount > 0 ? `Sync ${syncCount} now & enable` : 'Enable',
          onConfirm: async () => { await this._applyQSAutoSync(appType, true); },
          onCancel: null
        };
        return;
      }

      await this._applyQSAutoSync(appType, false);
    },

    async _applyQSAutoSync(appType, enabled) {
      const instanceId = this.mediaInstanceId[appType];
      if (!instanceId) return;

      const allQS = this.getQualitySizes(appType);
      const idx = this.selectedQSType[appType] || 0;
      const qsType = allQS[idx]?.type || '';

      const as = { enabled, type: qsType };
      this.qsAutoSync = { ...this.qsAutoSync, [appType]: as };
      try {
        await fetch(`/api/instances/${instanceId}/quality-sizes/auto-sync`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(as)
        });
      } catch (e) { console.error('_applyQSAutoSync:', e); }

      // Sync immediately when enabling
      if (enabled && this.qsChangeCount(appType) > 0) {
        await this.syncQualitySizes(appType);
      }
    },

    _qsDiffers(def, appType, qs, field) {
      return Math.abs(this._defFieldVal(appType, def, field) - this._qsTargetVal(appType, qs, field)) >= 0.05;
    },

    qsChangeCount(appType) {
      const trashQualities = this.getSelectedQS(appType);
      const defs = this.qsInstanceDefs[appType];
      if (!defs || !trashQualities.length) return 0;
      let count = 0;
      for (const qs of trashQualities) {
        const def = this._findInstanceDef(appType, qs.quality);
        if (!def) continue;
        if (['min', 'preferred', 'max'].some(f => this._qsDiffers(def, appType, qs, f))) {
          count++;
        }
      }
      return count;
    },

    qsHasRowChange(appType, qs) {
      const def = this._findInstanceDef(appType, qs.quality);
      if (!def) return false;
      return ['min', 'preferred', 'max'].some(f => this._qsDiffers(def, appType, qs, f));
    },

    async syncSingleQS(appType, qualityName) {
      const instanceId = this.mediaInstanceId[appType];
      if (!instanceId) return;
      const qs = this.getSelectedQS(appType).find(q => q.quality === qualityName);
      if (!qs) return;
      const def = this._findInstanceDef(appType, qualityName);
      if (!def) return;

      const target = {
        min: this._qsTargetVal(appType, qs, 'min'),
        preferred: this._qsTargetVal(appType, qs, 'preferred'),
        max: this._qsTargetVal(appType, qs, 'max')
      };

      try {
        const r = await fetch(`/api/instances/${instanceId}/quality-sizes/sync`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ definitions: [{ ...def, minSize: target.min, preferredSize: target.preferred, maxSize: target.max }] })
        });
        if (r.ok) {
          // Sonarr 5 keeps these sizes on each quality profile, so the shared
          // list it would be written to is not read any more. The backend says
          // so rather than reporting a sync that changed nothing.
          const d = await r.json().catch(() => ({}));
          if (d.perProfileOnly) {
            this.qsSyncResult = { ...this.qsSyncResult, [appType]: { ok: false, info: true, message: d.message } };
            return;
          }
          this.qsSyncResult = { ...this.qsSyncResult, [appType]: { ok: true, message: `Synced ${qualityName}` } };
          await this.loadInstanceQS(appType, instanceId);
        } else {
          const err = await r.json().catch(() => ({}));
          this.qsSyncResult = { ...this.qsSyncResult, [appType]: { ok: false, message: err.error || `Failed to sync ${qualityName}` } };
        }
      } catch (e) {
        this.qsSyncResult = { ...this.qsSyncResult, [appType]: { ok: false, message: e.message } };
      }
    },

    async syncQualitySizes(appType) {
      const instanceId = this.mediaInstanceId[appType];
      if (!instanceId) return;
      this.qsSyncing = { ...this.qsSyncing, [appType]: true };
      this.qsSyncResult = { ...this.qsSyncResult, [appType]: null };

      try {
        const trashQualities = this.getSelectedQS(appType);
        const defs = this.qsInstanceDefs[appType];
        const updated = [];

        for (const qs of trashQualities) {
          const def = this._findInstanceDef(appType, qs.quality);
          if (!def) continue;
          const target = {
            min: this._qsTargetVal(appType, qs, 'min'),
            preferred: this._qsTargetVal(appType, qs, 'preferred'),
            max: this._qsTargetVal(appType, qs, 'max')
          };
          if (this._qsDiffers(def, appType, qs, 'min') ||
              this._qsDiffers(def, appType, qs, 'preferred') ||
              this._qsDiffers(def, appType, qs, 'max')) {
            updated.push({ ...def, minSize: target.min, preferredSize: target.preferred, maxSize: target.max });
          }
        }

        if (updated.length === 0) {
          this.qsSyncResult = { ...this.qsSyncResult, [appType]: { ok: true, message: 'All values already match' } };
          return;
        }

        const r = await fetch(`/api/instances/${instanceId}/quality-sizes/sync`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ definitions: updated })
        });

        if (r.ok) {
          const d = await r.json().catch(() => ({}));
          if (d.perProfileOnly) {
            this.qsSyncResult = { ...this.qsSyncResult, [appType]: { ok: false, info: true, message: d.message } };
            return;
          }
          this.qsSyncResult = { ...this.qsSyncResult, [appType]: { ok: true, message: `Synced ${updated.length} quality sizes` } };
          await this.loadInstanceQS(appType, instanceId);
        } else {
          const err = await r.json().catch(() => ({}));
          this.qsSyncResult = { ...this.qsSyncResult, [appType]: { ok: false, message: err.error || 'Sync failed' } };
        }
      } catch (e) {
        this.qsSyncResult = { ...this.qsSyncResult, [appType]: { ok: false, message: e.message } };
      } finally {
        this.qsSyncing = { ...this.qsSyncing, [appType]: false };
      }
    },

  },
};
