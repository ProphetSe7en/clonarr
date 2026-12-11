package core

// NamingChange describes one naming field that the scheduled auto-sync loop
// re-applied after a TRaSH guide change, for the optional notification.
type NamingChange struct {
	FieldLabel string // human label, e.g. "Standard Movie Format"
	Scheme     string // the scheme the field follows, e.g. "plex-imdb"
	OldPattern string // pattern on the instance before this apply ("" if unset)
	NewPattern string // pattern applied (the scheme's pattern)
	Reason     string // "update" (TRaSH guide changed) or "drift" (corrected a direct Arr edit)
}

// namingField renders a labelled pattern value as a plain code block (monospace,
// uncoloured — neutral) under its label, for the naming notifications.
func namingField(label, value string) string {
	return label + "\n```\n" + value + "\n```\n"
}

// namingRenameHint follows a naming format change: the Arr renames new
// files only.
const namingRenameHint = "Files already in the library keep their old names; Check files on the Naming page shows which would get a new one."

// namingUpdateWhen says whether a guide update also applies on its own.
func namingUpdateWhen(cfg Config, instanceID, field string) string {
	if _, ok := cfg.NamingAutoSync[instanceID][field]; ok {
		return ", or it applies on the next scheduled sync"
	}
	return ""
}

// appColor is the Arr app's brand colour for a notification embed, matching the
// UI's --sonarr-color / --radarr-color.
func appColor(appType string) int {
	if appType == "radarr" {
		return 0xffc230 // Radarr gold
	}
	return 0x35c5f4 // Sonarr blue
}

// namingDiffMarked returns ONLY the changed segment of old → new — the shared
// prefix/suffix are dropped, since the full values are already shown in their own
// fields above. Renders "+ added", "- removed", or "old → new". Neutral; meant for
// a plain code block so it carries no colour.
func namingDiffMarked(oldP, newP string) string {
	p := 0
	for p < len(oldP) && p < len(newP) && oldP[p] == newP[p] {
		p++
	}
	s := 0
	for s < len(oldP)-p && s < len(newP)-p && oldP[len(oldP)-1-s] == newP[len(newP)-1-s] {
		s++
	}
	oldMid := oldP[p : len(oldP)-s]
	newMid := newP[p : len(newP)-s]
	switch {
	case oldMid == "" && newMid == "":
		return "(no change)"
	case oldMid == "":
		return "+" + newMid
	case newMid == "":
		return "-" + oldMid
	default:
		return oldMid + " → " + newMid
	}
}

// NotifyNamingAutoSync fires the optional "naming auto-sync applied" notification:
// the scheduled loop re-applied a field because TRaSH changed that scheme's
// pattern (old → new). Off by default; dispatches only to agents with
// OnNamingAutoSync. No opt-in → cheap no-op. NOT fired for manual Sync or
// apply-on-enable — those are user-initiated and already shown in the UI.
func (app *App) NotifyNamingAutoSync(instanceName, appType string, changes []NamingChange) {
	if len(changes) == 0 {
		return
	}
	cfg := app.Config.Get()

	hasOptIn := false
	for _, agent := range cfg.AutoSync.NotificationAgents {
		if agent.Events.OnNamingAutoSync {
			hasOptIn = true
			break
		}
	}
	if !hasOptIn {
		return
	}

	// One notification per changed format. The wording reflects WHY the field was
	// re-applied — a TRaSH guide update, or correction of a direct Arr edit (drift).
	// Full old/new render in plain code blocks; the Diff shows only the changed
	// segment (the full values are already above). Embed uses the Arr app colour.
	for _, c := range changes {
		old := c.OldPattern
		if old == "" {
			old = "(not set)"
		}
		var title, intro, oldLabel, newLabel string
		if c.Reason == "drift" {
			title = "Naming drift corrected · " + c.FieldLabel
			intro = "**" + c.FieldLabel + "** was changed directly in **" + instanceName + "**; auto-sync put it back to " + c.Scheme + ":"
			oldLabel, newLabel = "Was", "Restored to"
		} else {
			title = "Naming updated · " + c.FieldLabel
			intro = "A TRaSH guide update changed **" + c.FieldLabel + "** on **" + instanceName + "** (following " + c.Scheme + "):"
			oldLabel, newLabel = "Old name", "Updated"
		}
		msg := intro + "\n" +
			namingField(oldLabel, old) +
			namingField(newLabel, c.NewPattern) +
			"Diff\n```\n" + namingDiffMarked(c.OldPattern, c.NewPattern) + "\n```"
		if c.Reason != "drift" {
			msg += "\n" + namingRenameHint
		}
		payload := NotificationPayload{
			Title:    title,
			Message:  msg,
			Color:    appColor(appType),
			Severity: NotificationSeverityInfo,
			Route:    NotificationRouteDefault,
		}
		for _, agent := range cfg.AutoSync.NotificationAgents {
			if !agent.Events.OnNamingAutoSync {
				continue
			}
			app.DispatchNotificationAgent(agent, payload)
		}
	}
}

// NotifyNamingDriftDetected fires the Arr-drift notification for naming: a field
// that auto-syncs was changed directly in Arr, so it no longer matches the scheme.
// Reuses the existing "Arr drift detected" (OnDriftDetected) event so drift on
// profiles, custom formats, and naming all land under one toggle. One notification
// per format; no opt-in → cheap no-op. Flag only — never rewrites Arr.
func (app *App) NotifyNamingDriftDetected(events []namingDriftEvent) {
	if len(events) == 0 {
		return
	}
	cfg := app.Config.Get()

	hasOptIn := false
	for _, agent := range cfg.AutoSync.NotificationAgents {
		if agent.Events.OnDriftDetected {
			hasOptIn = true
			break
		}
	}
	if !hasOptIn {
		return
	}

	for _, ev := range events {
		for _, f := range ev.Fields {
			msg := "Naming was changed directly in **" + ev.InstanceName + "**, so it no longer matches what clonarr applied:\n\n" +
				"**" + NamingFieldLabel(f.Field) + "**\n" +
				namingField("Now", f.Current)
			if f.Expected != "" {
				msg += namingField("Should be", f.Expected) +
					"Diff\n```\n" + namingDiffMarked(f.Current, f.Expected) + "\n```\n"
			}
			msg += "\nUse Sync in clonarr to re-apply."

			payload := NotificationPayload{
				Title:    "Naming drift · " + NamingFieldLabel(f.Field),
				Message:  msg,
				Color:    appColor(ev.AppType),
				Severity: NotificationSeverityWarning,
				Route:    NotificationRouteDefault,
			}
			for _, agent := range cfg.AutoSync.NotificationAgents {
				if !agent.Events.OnDriftDetected {
					continue
				}
				app.DispatchNotificationAgent(agent, payload)
			}
		}
	}
}

// NotifyNamingBoth fires ONE combined notification for a field that is both
// drifted (changed directly in Arr) AND has a TRaSH guide update available.
// Sending the separate drift + update notifications would show the identical
// Now → guide diff twice, so this states both facts once. Dispatches to agents
// subscribed to either the Arr-drift event (OnDriftDetected) or the naming
// lifecycle event (OnNamingAutoSync), so whichever the user opted into delivers
// it (each agent gets it at most once). Embed uses the Arr app colour.
func (app *App) NotifyNamingBoth(events []namingDriftEvent) {
	if len(events) == 0 {
		return
	}
	cfg := app.Config.Get()

	hasOptIn := false
	for _, agent := range cfg.AutoSync.NotificationAgents {
		if agent.Events.OnDriftDetected || agent.Events.OnNamingAutoSync {
			hasOptIn = true
			break
		}
	}
	if !hasOptIn {
		return
	}

	for _, ev := range events {
		for _, f := range ev.Fields {
			old := f.Current
			if old == "" {
				old = "(not set)"
			}
			msg := "**" + NamingFieldLabel(f.Field) + "** was changed directly in **" + ev.InstanceName +
				"** AND a TRaSH guide update is available.\n" +
				namingField("Now", old)
			if f.Expected != "" {
				msg += namingField("Target", f.Expected) +
					"Diff\n```\n" + namingDiffMarked(f.Current, f.Expected) + "\n```\n"
			}
			msg += "\nSync in clonarr applies the current guide pattern (fixes both)."

			payload := NotificationPayload{
				Title:    "Naming changed and update available · " + NamingFieldLabel(f.Field),
				Message:  msg,
				Color:    appColor(ev.AppType),
				Severity: NotificationSeverityWarning,
				Route:    NotificationRouteDefault,
			}
			for _, agent := range cfg.AutoSync.NotificationAgents {
				if !agent.Events.OnDriftDetected && !agent.Events.OnNamingAutoSync {
					continue
				}
				app.DispatchNotificationAgent(agent, payload)
			}
		}
	}
}

// NotifyNamingPending fires in "Wait before applying" mode when a naming change
// (guide update or Arr-side drift) is first detected for a bound field: it tells
// the user the change will be auto-applied after the delay. The actual apply later
// fires NotifyNamingAutoSync. Gated on OnNamingAutoSync (the naming lifecycle event);
// embed uses the Arr app colour.
func (app *App) NotifyNamingPending(instanceName, appType, fieldLabel, reason string, delayMinutes int, oldPattern, newPattern string) {
	cfg := app.Config.Get()

	hasOptIn := false
	for _, agent := range cfg.AutoSync.NotificationAgents {
		if agent.Events.OnNamingAutoSync {
			hasOptIn = true
			break
		}
	}
	if !hasOptIn {
		return
	}

	what := "A TRaSH guide update"
	if reason == "drift" {
		what = "A direct edit in Radarr/Sonarr"
	}
	old := oldPattern
	if old == "" {
		old = "(not set)"
	}
	msg := what + " changed **" + fieldLabel + "** on **" + instanceName +
		"**. Auto-sync will apply it in " + humanizeMinutes(delayMinutes) + ".\n" +
		namingField("Now", old) +
		namingField("Will be", newPattern) +
		"Diff\n```\n" + namingDiffMarked(oldPattern, newPattern) + "\n```"

	payload := NotificationPayload{
		Title:    "Naming change pending · " + fieldLabel,
		Message:  msg,
		Color:    appColor(appType),
		Severity: NotificationSeverityInfo,
		Route:    NotificationRouteDefault,
	}
	for _, agent := range cfg.AutoSync.NotificationAgents {
		if !agent.Events.OnNamingAutoSync {
			continue
		}
		app.DispatchNotificationAgent(agent, payload)
	}
}

// NotifyNamingUpdateAvailable fires in Notify mode when a TRaSH guide update is
// available for a bound/synced naming format (detected from the upstream side-ref,
// no pull). One per format; shows Now (applied) / New (guide) / Diff. Gated on
// OnNamingAutoSync (the naming lifecycle event); embed uses the Arr app colour.
func (app *App) NotifyNamingUpdateAvailable(events []namingDriftEvent) {
	if len(events) == 0 {
		return
	}
	cfg := app.Config.Get()

	hasOptIn := false
	for _, agent := range cfg.AutoSync.NotificationAgents {
		if agent.Events.OnNamingAutoSync {
			hasOptIn = true
			break
		}
	}
	if !hasOptIn {
		return
	}

	for _, ev := range events {
		for _, f := range ev.Fields {
			old := f.Current
			if old == "" {
				old = "(not set)"
			}
			msg := "A TRaSH guide update is available for **" + NamingFieldLabel(f.Field) + "** on **" + ev.InstanceName + "**.\n" +
				namingField("Now", old)
			if f.Expected != "" {
				msg += namingField("New", f.Expected) +
					"Diff\n```\n" + namingDiffMarked(f.Current, f.Expected) + "\n```\n"
			}
			msg += "\nApply it from Movie/Episode Naming (Update all / Sync now)" + namingUpdateWhen(cfg, ev.InstanceID, f.Field) + ". " + namingRenameHint

			payload := NotificationPayload{
				Title:    "Naming update available · " + NamingFieldLabel(f.Field),
				Message:  msg,
				Color:    appColor(ev.AppType),
				Severity: NotificationSeverityInfo,
				Route:    NotificationRouteDefault,
			}
			for _, agent := range cfg.AutoSync.NotificationAgents {
				if !agent.Events.OnNamingAutoSync {
					continue
				}
				app.DispatchNotificationAgent(agent, payload)
			}
		}
	}
}
