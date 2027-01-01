package api

import "net/http"

func (s *Server) registerRoutes(mux *http.ServeMux) {
	// UI manifest - static metadata (enum lists, agent field specs, category
	// colors) consumed once by the frontend on init. Single source of truth
	// shared with backend validators in core/enums.go and core/categories.go.
	mux.HandleFunc("GET /api/ui/manifest", s.handleGetUIManifest)

	// core.Config
	mux.HandleFunc("GET /api/config", s.handleGetConfig)
	mux.HandleFunc("PUT /api/config", s.handleUpdateConfig)

	// Instances
	mux.HandleFunc("GET /api/instances", s.handleListInstances)
	mux.HandleFunc("POST /api/instances", s.handleCreateInstance)
	mux.HandleFunc("PUT /api/instances/{id}", s.handleUpdateInstance)
	mux.HandleFunc("DELETE /api/instances/{id}", s.handleDeleteInstance)
	mux.HandleFunc("PUT /api/instances/{id}/auto-sync-paused", s.handleSetInstanceAutoSyncPaused)
	mux.HandleFunc("POST /api/instances/{id}/test", s.handleTestInstance)
	mux.HandleFunc("POST /api/test-connection", s.handleTestConnection)
	mux.HandleFunc("GET /api/instances/{id}/profiles", s.handleInstanceProfiles)
	mux.HandleFunc("PUT /api/instances/{id}/profiles/{profileId}/rename", s.handleRenameProfile)
	mux.HandleFunc("GET /api/instances/{id}/languages", s.handleInstanceLanguages)
	mux.HandleFunc("GET /api/instances/{id}/cfs", s.handleInstanceCFs)
	mux.HandleFunc("POST /api/instances/{id}/cfs/add", s.handleAddCFsToInstance)
	mux.HandleFunc("POST /api/instances/{id}/cfs/manage", s.handleManageExistingCF)
	mux.HandleFunc("GET /api/sandbox/state/{appType}", s.handleSandboxGet)
	mux.HandleFunc("PUT /api/sandbox/state/{appType}", s.handleSandboxPut)
	mux.HandleFunc("GET /api/instances/{id}/quality-sizes", s.handleInstanceQualitySizes)
	mux.HandleFunc("POST /api/instances/{id}/quality-sizes/sync", s.handleSyncQualitySizes)
	mux.HandleFunc("GET /api/instances/{id}/quality-sizes/overrides", s.handleGetQSOverrides)
	mux.HandleFunc("PUT /api/instances/{id}/quality-sizes/overrides", s.handleSaveQSOverrides)
	mux.HandleFunc("GET /api/instances/{id}/quality-sizes/auto-sync", s.handleGetQSAutoSync)
	mux.HandleFunc("PUT /api/instances/{id}/quality-sizes/auto-sync", s.handleSaveQSAutoSync)
	mux.HandleFunc("GET /api/instances/{id}/quality-definitions", s.handleQualityDefinitions)
	mux.HandleFunc("GET /api/instances/{id}/profile-export/{profileId}", s.handleInstanceProfileExport)
	mux.HandleFunc("POST /api/instances/{id}/backups", s.handleBackupCreate)
	mux.HandleFunc("GET /api/backups", s.handleBackupList)
	mux.HandleFunc("GET /api/backups/schedule", s.handleBackupScheduleGet)
	mux.HandleFunc("PUT /api/backups/schedule", s.handleBackupScheduleSave)
	mux.HandleFunc("GET /api/backups/file", s.handleBackupDownload)
	mux.HandleFunc("DELETE /api/backups/file", s.handleBackupDelete)
	mux.HandleFunc("POST /api/instances/{id}/restore/preview", s.handleRestorePreview)
	mux.HandleFunc("POST /api/instances/{id}/restore/apply", s.handleRestoreApply)
	mux.HandleFunc("POST /api/clonarr/backups", s.handleClonarrBackupCreate)
	mux.HandleFunc("POST /api/clonarr/restore/preview", s.handleClonarrRestorePreview)
	mux.HandleFunc("POST /api/clonarr/restore/apply", s.handleClonarrRestoreApply)
	mux.HandleFunc("GET /api/instances/{id}/naming", s.handleGetInstanceNaming)
	mux.HandleFunc("PUT /api/instances/{id}/naming", s.handleApplyNaming)
	mux.HandleFunc("GET /api/instances/{id}/naming/auto-sync", s.handleGetNamingAutoSync)
	mux.HandleFunc("PUT /api/instances/{id}/naming/auto-sync", s.handleSaveNamingAutoSync)
	mux.HandleFunc("GET /api/instances/{id}/naming/applied", s.handleGetNamingApplied)
	mux.HandleFunc("POST /api/naming/drift-check", s.handleNamingDriftCheck)
	mux.HandleFunc("POST /api/instances/{id}/naming/sync", s.handleNamingSync)
	mux.HandleFunc("GET /api/instances/{id}/naming/changes", s.handleGetNamingChanges)
	mux.HandleFunc("POST /api/instances/{id}/naming/restore-field", s.handleRestoreNamingField)
	mux.HandleFunc("GET /api/instances/{id}/compare", s.handleCompareProfile)
	mux.HandleFunc("POST /api/instances/{id}/profile-cfs/remove", s.handleRemoveProfileCFs)
	mux.HandleFunc("POST /api/instances/{id}/profile-cfs/sync-one", s.handleSyncSingleCF)

	// TRaSH
	mux.HandleFunc("GET /api/trash/status", s.handleTrashStatus)
	mux.HandleFunc("POST /api/trash/pull", s.handleTrashPull)
	mux.HandleFunc("POST /api/trash/reset", s.handleTrashReset)
	mux.HandleFunc("POST /api/trash/local-source/seed", s.handleLocalSourceSeed)
	mux.HandleFunc("POST /api/trash/local-source/clean", s.handleLocalSourceClean)
	mux.HandleFunc("GET /api/trash/{app}/cfs", s.handleTrashCFs)
	mux.HandleFunc("GET /api/trash/{app}/score-contexts", s.handleTrashScoreContexts)
	mux.HandleFunc("GET /api/trash/{app}/cf-groups", s.handleTrashCFGroups)
	mux.HandleFunc("GET /api/trash/{app}/profiles", s.handleTrashProfiles)
	mux.HandleFunc("GET /api/trash/{app}/profiles/descriptions", s.handleTrashProfileDescriptions)
	mux.HandleFunc("GET /api/trash/{app}/profiles/{id}", s.handleTrashProfileDetail)
	mux.HandleFunc("GET /api/trash/{app}/quality-sizes", s.handleTrashQualitySizes)
	mux.HandleFunc("GET /api/trash/{app}/naming", s.handleTrashNaming)
	mux.HandleFunc("GET /api/trash/{app}/conflicts", s.handleTrashConflicts)

	// Import
	mux.HandleFunc("POST /api/import/profile", s.handleImportProfile)
	mux.HandleFunc("GET /api/import/{app}/profiles", s.handleGetImportedProfiles)
	mux.HandleFunc("GET /api/import/profiles/{id}/detail", s.handleImportedProfileDetail)
	mux.HandleFunc("PUT /api/import/profiles/{id}", s.handleUpdateImportedProfile)
	mux.HandleFunc("DELETE /api/import/profiles/{id}", s.handleDeleteImportedProfile)

	// Custom Profiles
	mux.HandleFunc("GET /api/trash/{app}/quality-presets", s.handleQualityPresets)
	mux.HandleFunc("GET /api/trash/{app}/all-cfs", s.handleAllCFsCategorized)
	mux.HandleFunc("POST /api/custom-profiles", s.handleCreateCustomProfile)
	mux.HandleFunc("PUT /api/custom-profiles/{id}", s.handleUpdateCustomProfile)
	mux.HandleFunc("GET /api/builder/{app}/start", s.handleBuilderStart)
	mux.HandleFunc("POST /api/builder/{app}/start-file", s.handleBuilderStartFile)
	mux.HandleFunc("POST /api/builder/{app}/trash-export", s.handleBuilderTrashExport)

	// Custom CFs
	mux.HandleFunc("GET /api/custom-cfs/{app}", s.handleListCustomCFs)
	mux.HandleFunc("POST /api/custom-cfs", s.handleCreateCustomCFs)
	mux.HandleFunc("DELETE /api/custom-cfs/{id}", s.handleDeleteCustomCF)
	mux.HandleFunc("PUT /api/custom-cfs/{id}", s.handleUpdateCustomCF)
	mux.HandleFunc("POST /api/custom-cfs/import-from-instance", s.handleImportCFsFromInstance)
	mux.HandleFunc("GET /api/customformat/schema/{app}", s.handleCFSchema)

	// CF Groups - user-created TRaSH-style custom-format groups saved locally
	// so they can be iterated on (edit, duplicate, redownload). The "Download
	// JSON" action exports a TRaSH-schema file suitable for contributing
	// upstream; the local store keeps extra fields (id, appType, timestamps).
	mux.HandleFunc("GET /api/cf-groups/{app}", s.handleListCFGroups)
	mux.HandleFunc("POST /api/cf-groups/{app}", s.handleCreateCFGroup)
	mux.HandleFunc("PUT /api/cf-groups/{app}/{id}", s.handleUpdateCFGroup)
	mux.HandleFunc("DELETE /api/cf-groups/{app}/{id}", s.handleDeleteCFGroup)

	// Sync
	mux.HandleFunc("POST /api/sync/dry-run", s.handleDryRun)
	mux.HandleFunc("POST /api/sync/apply", s.handleApply)

	// Sync History
	mux.HandleFunc("GET /api/instances/{id}/sync-history", s.handleSyncHistory)
	mux.HandleFunc("GET /api/instances/{id}/sync-history/{arrProfileId}/changes", s.handleProfileChangeHistory)
	mux.HandleFunc("DELETE /api/instances/{id}/sync-history/{arrProfileId}", s.handleDeleteSyncHistory)

	// Auto-Sync
	mux.HandleFunc("GET /api/auto-sync/settings", s.handleGetAutoSyncSettings)
	mux.HandleFunc("PUT /api/auto-sync/settings", s.handleSaveAutoSyncSettings)
	// Notification agents: each provider (Discord, Gotify, Pushover) is
	// configured as an independent agent with its own credentials and event
	// subscriptions. Use the inline route to test before saving, or the
	// saved-agent route to re-test an existing agent by ID.
	mux.HandleFunc("GET /api/auto-sync/notification-agents", s.handleListNotificationAgents)
	mux.HandleFunc("POST /api/auto-sync/notification-agents", s.handleCreateNotificationAgent)
	mux.HandleFunc("PUT /api/auto-sync/notification-agents/{id}", s.handleUpdateNotificationAgent)
	mux.HandleFunc("DELETE /api/auto-sync/notification-agents/{id}", s.handleDeleteNotificationAgent)
	mux.HandleFunc("POST /api/auto-sync/notification-agents/test", s.handleTestNotificationAgentInline)
	mux.HandleFunc("POST /api/auto-sync/notification-agents/{id}/test", s.handleTestNotificationAgent)
	mux.HandleFunc("GET /api/auto-sync/rules", s.handleListAutoSyncRules)
	mux.HandleFunc("GET /api/auto-sync/rules/customizations", s.handleRuleCustomizations)
	mux.HandleFunc("POST /api/auto-sync/rules", s.handleCreateAutoSyncRule)
	mux.HandleFunc("PUT /api/auto-sync/rules/{id}", s.handleUpdateAutoSyncRule)
	mux.HandleFunc("DELETE /api/auto-sync/rules/{id}", s.handleDeleteAutoSyncRule)
	mux.HandleFunc("POST /api/auto-sync/rules/{id}/add-cf", s.handleAddCFToRule)
	mux.HandleFunc("POST /api/auto-sync/rules/{id}/restore", s.handleRestoreAutoSyncRule)
	mux.HandleFunc("GET /api/auto-sync/rules/{id}/export", s.handleExportRule)
	mux.HandleFunc("POST /api/auto-sync/rules/import", s.handleImportRule)
	// Per-profile quality sizes (Sonarr v5 and later, where sizes live on the
	// profile rather than in the shared definition list).
	mux.HandleFunc("GET /api/profile-quality-sizes", s.handleProfileQualitySizes)
	mux.HandleFunc("POST /api/quality-size-sets", s.handleSaveQualitySizeSet)
	mux.HandleFunc("DELETE /api/quality-size-sets/{id}", s.handleDeleteQualitySizeSet)

	// External widget summary (homepage, glance, etc.) - stable contract
	mux.HandleFunc("GET /api/widget/summary", s.handleWidgetSummary)

	// Profile Sync - config + telemetry
	mux.HandleFunc("GET /api/profile-sync", s.handleGetProfileSync)
	mux.HandleFunc("PUT /api/profile-sync", s.handlePutProfileSync)
	mux.HandleFunc("POST /api/profile-sync/check", s.handleProfileSyncCheck)
	mux.HandleFunc("POST /api/drift/check", s.handleDriftCheck)
	mux.HandleFunc("POST /api/cf-drift/apply", s.handleCFDriftApply)
	mux.HandleFunc("GET /api/cf-drift/diff", s.handleCFDriftDiff)
	mux.HandleFunc("GET /api/cf-sync-rules/{appType}", s.handleCFSyncRules)

	// Cleanup events
	mux.HandleFunc("GET /api/cleanup-events", s.handleCleanupEvents)
	mux.HandleFunc("GET /api/auto-sync/events", s.handleAutoSyncEvents)

	// Debug logging
	mux.HandleFunc("POST /api/debug/log", s.handleDebugLog)
	mux.HandleFunc("GET /api/debug/log/download", s.handleDebugDownload)

	// Cleanup
	mux.HandleFunc("POST /api/instances/{id}/cleanup/scan", s.handleCleanupScan)
	mux.HandleFunc("POST /api/instances/{id}/cleanup/apply", s.handleCleanupApply)
	mux.HandleFunc("GET /api/instances/{id}/cleanup/keep", s.handleGetCleanupKeep)
	mux.HandleFunc("PUT /api/instances/{id}/cleanup/keep", s.handleSaveCleanupKeep)

	// Rename check (read only)
	mux.HandleFunc("GET /api/rename/summary", s.handleRenameSummary)
	mux.HandleFunc("GET /api/instances/{id}/titles", s.handleInstanceTitles)
	mux.HandleFunc("GET /api/instances/{id}/tagged", s.handleTaggedGet)
	mux.HandleFunc("PUT /api/instances/{id}/tagged", s.handleTaggedPut)
	mux.HandleFunc("GET /api/rename/all", s.handleRenameAllGet)
	mux.HandleFunc("POST /api/rename/all/check", s.handleRenameAllStart("check"))
	mux.HandleFunc("POST /api/rename/all/rename", s.handleRenameAllStart("rename"))
	mux.HandleFunc("POST /api/rename/all/stop", s.handleRenameAllStop)
	mux.HandleFunc("POST /api/instances/{id}/rename/scan", s.handleRenameScanStart)
	mux.HandleFunc("GET /api/instances/{id}/rename/offer", s.handleRenameOffer)
	mux.HandleFunc("GET /api/instances/{id}/rename/auto", s.handleRenameAutoGet)
	mux.HandleFunc("PUT /api/instances/{id}/rename/auto", s.handleRenameAutoPut)
	mux.HandleFunc("DELETE /api/instances/{id}/rename/offer", s.handleRenameOfferDismiss)
	mux.HandleFunc("GET /api/instances/{id}/rename/scan", s.handleRenameScanGet)
	mux.HandleFunc("POST /api/instances/{id}/rename/scan/cancel", s.handleRenameScanCancel)
	mux.HandleFunc("POST /api/instances/{id}/rename/run", s.handleRenameRunStart)
	mux.HandleFunc("GET /api/instances/{id}/rename/run", s.handleRenameRunGet)
	mux.HandleFunc("POST /api/instances/{id}/rename/run/stop", s.handleRenameRunStop)
	mux.HandleFunc("GET /api/instances/{id}/upgrade/settings", s.handleUpgradeSettingsGet)
	mux.HandleFunc("PUT /api/instances/{id}/upgrade/settings", s.handleUpgradeSettingsPut)
	mux.HandleFunc("GET /api/instances/{id}/upgrade/plan", s.handleUpgradePlan)
	mux.HandleFunc("POST /api/instances/{id}/upgrade/run", s.handleUpgradeRunStart)
	mux.HandleFunc("GET /api/instances/{id}/upgrade/run", s.handleUpgradeRunGet)
	mux.HandleFunc("POST /api/instances/{id}/upgrade/run/stop", s.handleUpgradeRunStop)
	mux.HandleFunc("GET /api/instances/{id}/upgrade/state", s.handleUpgradeState)
	mux.HandleFunc("GET /api/instances/{id}/upgrade/history", s.handleUpgradeHistory)
	mux.HandleFunc("GET /api/upgrade/running", s.handleUpgradeRunning)
	mux.HandleFunc("GET /api/upgrade/summary", s.handleUpgradeSummary)
	mux.HandleFunc("POST /api/upgrade/queue", s.handleUpgradeQueue)
	mux.HandleFunc("DELETE /api/instances/{id}/upgrade/queue", s.handleUpgradeUnqueue)
	mux.HandleFunc("GET /api/overview/cards", s.handleOverviewCardsGet)
	mux.HandleFunc("PUT /api/overview/cards/{app}", s.handleOverviewCardsPut)
	mux.HandleFunc("GET /api/overview/{id}", s.handleOverview)

	// Scoring Sandbox
	mux.HandleFunc("POST /api/prowlarr/test", s.handleTestProwlarr)
	mux.HandleFunc("GET /api/scoring/prowlarr/indexers", s.handleScoringProwlarrIndexers)
	mux.HandleFunc("POST /api/scoring/prowlarr/search", s.handleScoringProwlarrSearch)
	mux.HandleFunc("POST /api/scoring/parse", s.handleScoringParse)
	mux.HandleFunc("POST /api/scoring/parse/batch", s.handleScoringParseBatch)
	mux.HandleFunc("GET /api/scoring/profile-scores", s.handleScoringProfileScores)
	mux.HandleFunc("POST /api/scoring/share", s.handleScoringShare)
	mux.HandleFunc("POST /api/scoring/generate-titles", s.handleScoringGenerateTitles)

	// Scoring Generator (back-solve CF scores from a ranked release list).
	// Gated in the UI by Advanced Mode, same as the Scoring Sandbox.
	mux.HandleFunc("GET /api/calculator/{app}/doc", s.handleCalcDocGet)
	mux.HandleFunc("PUT /api/calculator/{app}/doc", s.handleCalcDocSave)
	mux.HandleFunc("POST /api/calculator/test", s.handleCalcTest)
	mux.HandleFunc("POST /api/calculator/calc", s.handleCalcCalculate)
	mux.HandleFunc("GET /api/calculator/grab-titles", s.handleCalcGrabTitles)
}
