# Changelog

## v3.9.2

Exported sync rules are easier to read and share.

### Improved

- **Exported sync rules are named after the profile as it is written.** Exporting a rule for "SQP-TV (WEB-1080p)" downloads `SQP-TV (WEB-1080p).json`.
- **Exported sync rules name every format.** The file lists formats by id. It now also has `formatNames` in the rule, with the name of each format the rule turns on, turns off or scores, so you can see what is what when you read the file. Import still matches formats by id.

### Fixed

- **A sync rule's notes are kept when the rule is made.** Notes written in the profile editor were saved only for a profile that already had a sync rule. Create New, Apply & Sync onto a profile with no rule yet, and turning on Auto-sync for a new profile made the rule without them.
- **Notes come along when a shared file opens as an imported profile**, which happens when you don't have the TRaSH-Guides profile it is built on, or it is not built on one.

## v3.9.1

Fixes for sharing profiles with Import sync rule, and every import dialog now tells you where a file belongs.

### Improved

- **An exported or shared sync rule keeps its name.** The file carries the name the profile has in Radarr or Sonarr. The download is named after it, and **Import sync rule** offers that name for the new profile instead of the name of the TRaSH-Guides profile it is built on.
- **Every import dialog recognises the file you give it.** If the file belongs somewhere else, for example a sync rule pasted into Profile Builder's Import, the dialog says what it is and where it goes, with a button that opens the right place with the file filled in. Each import dialog also has a short line saying what it is for.
- **Getting Started has a "Sharing and importing files" section** that lists which file is imported where.

### Changed

- **Renamed:** Import & Compare is now **Compare and adopt**, and the Scoring Sandbox's Share / Import config is now **Share / Load for testing**.

### Fixed

- **Turning a format back on in a group the rule had switched off now sticks.** When a rule left out every format of a group that is on by default (for example Golden Rule HD on WEB-1080p), turning one back on in the Profile Editor showed it as on, but Apply saved it as still left out, so sync and Export kept it off. This affected pick-one groups such as Golden Rule HD and UHD, and required formats turned back on with the lock. Open the rule, turn the format on again and Apply.
- **Sync rules list each format once.** A rule could list the same format more than once, in the saved rule and in exported files, and the Excluded CFs count on the rule counted it twice. What syncs does not change.

## v3.9.0

Backup & Restore is rebuilt: Clonarr now keeps backups of each Radarr and Sonarr instance and of itself on disk, on a schedule, and restores them with a preview of what changes. Clonarr also fetches the TRaSH guides on older kernels, such as many Synology models.

### New: Backup & Restore

**Tools > Maintenance > Backup & Restore** lists each Radarr and Sonarr instance and Clonarr itself as a row, with its backups saved in `/config/backups`.

- **What an instance backup holds:** quality profiles, custom formats, naming, quality sizes, and Clonarr's sync rules for those profiles. Movies, series, indexers and the other Arr settings are not in it; Radarr's and Sonarr's own backup covers those.
- **Backup now** on a row saves one at once. You can also download a backup, or upload one to restore.
- **Schedule:** one schedule for every instance, every 24 hours at 03:00 unless you change it. Untick **Scheduled** on a row to leave it out. A backup that holds the same as the newest one is not saved again, so the backups you keep are different versions, not one per day.
- **Keep** decides how many are kept, 10 by default. Scheduled backups, backups taken by hand and backups taken before a restore are counted apart, so one kind never pushes out another.
- **Notifications:** turn on **Scheduled backup failed** or **Scheduled backup saved** for a notification agent. Agents that already tell you about failed syncs get **Scheduled backup failed** turned on.

### New: Restore with a preview

- **Restore** on a row lists every profile and custom format, plus naming and quality sizes, with what differs from the instance now. Items that are the same are not ticked, and nothing is removed unless you ask for it.
- **Copy between instances:** a backup of one instance can be restored to another instance of the same app.
- **Profiles a sync rule manages** can be restored **with its sync rule** (synced on today's guide) or **exactly as in the backup** (auto-sync for the rule is turned off, so the next sync does not change it back).
- **Undo:** every restore first saves a backup of the instance as it is, marked **Before a restore**. Restoring it puts the instance and its sync rules back as they were.
- **Restore Clonarr:** shows each part (settings, instances and sync rules, own custom formats, imported profiles, Upgrade Search and rename settings, Scoring Sandbox) with what it changes. Your login, trusted networks and proxies, and URL base stay as they are.

### Improved

- **Scoring Sandbox: share your edited scores as a sync rule.** On a profile built on a TRaSH profile, **Share / Import config** now gives the same file as **Export sync rule**. Use **Import sync rule** on Profiles to make it a profile in Radarr or Sonarr; formats you did not change keep following the guide, and your own custom formats travel with it. The file also carries the whole edited profile, so it works for a profile that is not built on a TRaSH profile, or one the other person does not have (a profile still being tried out, for example): **Import sync rule** then saves it as an imported profile with your scores, ready for **Create New**. The sandbox loads these files and sync rules exported from Profiles, as well as score configs saved earlier (those load as changes to their profile, so sharing them again gives the new file). Download and upload buttons added.
- **Import sync rule can update a profile you already have.** After importing, **Apply & Sync** offers **Create a new profile** or **Update an existing profile** in Radarr or Sonarr. Updating replaces that profile's sync rule with the imported one, after a confirm that says so; auto-sync stays as it was.
- **Scoring Sandbox keeps your Score Editor changes** in the browser, per profile, together with the profile you scored against, so a reload or an update no longer loses them. Close Editor or Reset clears them.
- **Automatic rename can do the whole library in one run.** Turn on **Whole library** and a run goes on in batches of **Per run** until everything that is safe to rename is done, instead of leaving the rest for the next scheduled run. Items are still renamed one at a time, and **Stop** ends the run after the item it is on.
- **Overview: the Upgrade Search card shows how many were upgraded this turn,** counting the items whose Upgrade Search grab was imported.

### Changed

- **Backup and Restore are no longer browser downloads only.** Backups are saved in `/config/backups` and listed on the page. Backups downloaded from earlier versions can still be uploaded and restored.

### Fixed

- **Fresh installs on older kernels can fetch the TRaSH guides** (#109, thanks @gitrulez). On Linux 3.10, used by many Synology models, the first fetch failed with "unable to get random bytes for temporary file", and Clonarr had no guide data.
- **Copy buttons work over plain HTTP.** In Export and other dialogs, Copy said Copied but nothing reached the clipboard. Copy now works there, and says so when the browser blocks it.
- **Export sync rule works for a profile not built on a TRaSH profile.** Importing such a file in another Clonarr failed with "This export has no base TRaSH-Guides profile". The file now carries the whole profile, and **Import sync rule** saves it as an imported profile, ready for **Create New**.
- **Profile Editor shows every format a TRaSH profile always syncs.** When a format from the profile's own list also sat in an optional group that is off, the editor and the profile overview showed it only inside that group, as off, although it was synced. For example CR (score 6) and other streaming services in the Sonarr profile [Anime] Remux-1080p, and MULTi in the French profiles. They now show as required with their score. What is synced is unchanged.
- **Profile Editor on imported profiles shows and syncs what the profile holds.** Some formats of an imported profile showed as off although they synced, and **Apply & Sync** or **Create New** also added the guide's group formats the profile does not have, often dozens with TRaSH scores. The editor now shows exactly the profile's formats with its own scores, and syncs those plus what you turn on, minus what you turn off. A sync rule saved from an imported profile with an earlier version can still hold those extra formats: open the profile, check it, and **Apply & Sync** again.
- **Overview: the Upgrade Search card shows the last run after a restart.** Before, Last run, Searched and Grabbed were empty until the next run.

## v3.8.0

Upgrade Search and rename now show every Radarr or Sonarr instance on one page, with Search all now, Rename all and copying settings between instances. Upgrade Search gets a title filter, a Sonarr season threshold, hours to leave alone and a way to search files the profile does not allow first. The one-page layout and several of these options follow dweagle's [Posterflow](https://github.com/dweagle/posterflow). Thanks @dweagle.

### New: Every instance on one page

The **Upgrade Search** tab lists each instance of the app as a row: whether it is on, searching or waiting its turn, the last run, when it runs next and how far it has come. Open a row for its settings, next run and history.

- **Search all now** starts every instance that is set up, one after the other. The confirm says how many searches go to your indexers.
- **Show all next runs** lists what each instance will search next.
- **Copy settings from** another instance fills the form. Tags and quality profiles are matched by name, and any this instance does not have are left out and named. Nothing is saved until you press Save.
- **Search now** while another instance is searching puts this one in line, so only one instance searches at a time.

### New: Rename tab

Rename has its own tab under Media Management, next to Upgrade Search, with every instance as a row showing automatic rename, the last check or rename, and when it runs next.

- **Check all** checks the files of every instance and changes nothing. **Rename all** renames what the latest checks found safe, one instance at a time. You can untick instances, and either can be stopped from the page.
- **Choose what to rename:** folders and files, files only, folders only, or on Sonarr only episode files whose title was TBA.
- **Title filter with Find** limits a check or an automatic rename to the titles you pick.
- Automatic rename can **ignore capitals and punctuation** in folder names, the same choices Check files already had.

### New: More Upgrade Search options

- **Title filter with Find:** search only the movies or series you pick. The filtered titles get their own turn.
- **Files the profile does not allow first:** search first what has a file in a quality the profile does not allow, or with a custom format scored -10000 or lower. The next-run list says why each one went first.
- **Season threshold (Sonarr):** instead of one search for the whole series, search each season where at least this share of the episodes is monitored. Specials and seasons with nothing aired are left out.
- **Don't run between:** keep automatic runs out of part of the day, for example the evening when Plex is busy. A run still going when it starts stops before its next search. Search now is not held back.
- **Manage** next to the ignore tag (and next to "Skip items tagged" for automatic rename) lists your titles with a tick for each one that has the tag. Ticking or unticking adds or removes the tag in Radarr or Sonarr.
- **Read progress.** On a big library, the next run and the confirm before a search show how far the library read has come, for example "1,600 of 7,000 movies, 22%".

### New: Time format

**Settings > Display > Time format** chooses Automatic (follows your browser language, as before), 24-hour or 12-hour. Times in Upgrade Search, rename, Overview, naming and sync history follow it, and the time pickers in Upgrade Search and automatic rename show hours the same way.

### Improved

- **Calmer settings** for Upgrade Search and automatic rename: labels on the left, help behind a **?**, picked tags and profiles shown on one line, and the schedule in its own block with the times of the next runs under it.
- **Unsaved changes are kept.** Leaving Upgrade Search or Rename with unsaved settings, by switching app, clicking a menu link, Back or reload, now asks first.
- **RLS Title Generator (Sonarr):** a **Season packs** option also makes each title as a season pack, for profiles that score packs and episodes differently.
- **RLS Title Generator:** **Replace the list** starts from an empty list, so titles from an earlier run with other choices do not mix in.

### Changed

- Rename moved from the Naming page to the new **Rename** tab. The Naming page keeps the naming formats and still offers to check your files after a naming change.

### Fixed

- **Big libraries: Upgrade Search and Overview no longer fail with "Failed to fetch" or "Client.Timeout exceeded".** Reading a library of a few thousand series could take longer than 30 seconds. These reads now run in the background and may take up to 5 minutes.
- **After an update, the browser loads the new version of the page.** An open tab or a caching proxy could keep using old scripts and styles.
- **RLS Title Generator on Sonarr makes episode titles.** It made movie titles, which Sonarr read as season 20 episode 26.
- **RLS Title Generator: tags match their format.** Some formats got a word that does not match on its own, so for example Retags never scored.
- **RLS Title Generator: qualities with no tier formats use the NoTier group,** and No-RlsGroup starts off. Before, these titles had no release group and also matched No-RlsGroup.
- **Scoring Sandbox: changing "Parse with" parses the list again** with the new instance, and the choice is remembered. Before, the list kept the matches from the first instance, so for example HDR formats could be missing.
- **Overview: the Upgrade Search card counts only instances that are set up,** and names them when there is more than one.

## v3.7.0

Clonarr now works on your library, not only on Radarr and Sonarr settings. It can rename your files to match your naming scheme, search your library for better releases a few at a time, and show what your library holds on a new Overview page. The rename and upgrade search logic is based on riyu963's scripts, used with permission. Thanks @riyu963.

### New: Rename your files

The Naming page has a new **Do my files need renaming?** check. It asks Radarr or Sonarr which files and folders would get a new name under your current naming scheme, and lists them with the old and new name side by side. Nothing is renamed by the check.

- **Pick what to rename.** Tick the movies, series or single files you want, and Clonarr renames them through Radarr or Sonarr. The rename runs in the background with a small progress box, so you can keep working.
- **Every old name is kept.** Clonarr logs the old name of each file and folder you picked before it asks Radarr or Sonarr to rename it, and afterwards the old names of subtitles and other extra files renamed along with them, when it can see them. Radarr and Sonarr cannot give an old name back, so this log is the only record of it.
- **Rename automatically.** Rename can run daily, weekly or monthly at a time you choose, with a limit on how many items one run renames.
- **Some renames wait for you.** Changes that need a look first are marked in the check and never renamed by an automatic run, for example an item whose folder has another ID or year than in Radarr or Sonarr, a file whose new name points to another episode, or an episode title that would become "TBA". You can still pick them and rename them yourself.
- **After a naming change,** Clonarr offers to check your files, so you can see what the new scheme renames before anything happens.

### New: Upgrade Search

A new **Upgrade Search** tab under Media Management searches your library for better releases a few at a time, until everything has been searched, then starts over. Each movie or series it searches gets a tag in Radarr or Sonarr, so it carries on where it left off after a restart.

- **Choose what to search:** everything, only what is below the cutoff, or only what is missing; monitored or not; by tag; and leave out anything released in the last few days. Search in name order, by date added, or lowest custom format score first.
- **Sonarr:** with Below cutoff or Missing, only the seasons with listed episodes are searched, either with one season search each, or like Sonarr's own Wanted search, with an episode search for a season that has just one listed episode. Seasons still airing can be left out.
- **See the next run before it happens.** The Next run card lists what the next run will search, and why anything is held back, for example a download already in the queue.
- **Search now, or on a schedule** every few hours, optionally from a start time so the runs keep to fixed times of day. Each search is waited for before the next one starts, with a pause in between, and a run can stop after a number of grabs.
- **History** shows each search, what was grabbed, the score before and after, and whether it imported.
- **One search at a time.** When you use Upgrade Search on several instances, only one of them searches at a time, Radarr and Sonarr included, so your indexers are not searched twice at once.
- An instance that cannot search or grab right now, for example with no indexer that has automatic search on, or no download client, is skipped, and the page says why.

Every search goes to all the indexers of the instance, and many indexers limit how many searches you may make per day. Start with a small number per run and a long interval.

### New: Overview

A new **Overview** page, first under Library in the menu, shows your library in cards: how many movies, series and episodes you have, what is missing or waiting, resolution, source, HDR and Dolby Vision, Atmos and lossless audio, how many files are below the profile's minimum score, what Upgrade Search has done lately, and whether automatic rename is on and when it runs next. A card can also split its numbers by tags you choose.

### New: Notifications for rename and Upgrade Search

Four new choices for each notification agent: **Upgrade Search run** and **Automatic rename run**, each with **Also when nothing was grabbed** or **Also when nothing was renamed**. All are off until you tick them.

**Note:** if you go back to v3.6.0 and then up again, these four choices need to be ticked again.

### Improved

- **Phones and tablets.** Clonarr has a layout for phones, and works on tablets and small laptop screens, including 1366x768 (#78).
- **Support links.** The sidebar and the About page link to GitHub Sponsors and Ko-fi, if you want to support Clonarr.

### Fixed

- **CF Group Builder: the ticked boxes match the group you have open.** Opening another group kept the boxes ticked from the one before.
- **Scoring Sandbox: adding custom formats to Radarr or Sonarr no longer reports a network error.** The formats were added, but a leftover step failed right after and showed "Network error adding CFs." The same step kept the import window open after importing a score config, and skipped scoring the compare profile again after you changed profile or instance.
- **The image is on Alpine 3.25,** with the latest Go security updates.

## v3.6.0

Quality sizes on Sonarr v5 can now follow the guide: a profile uses the size set TRaSH-Guides names for it, so anime profiles get anime sizes without you picking them. Clone copies a profile to another instance, even when a profile with that name already exists there, and URL Base can be set from Settings.

### New: Follow the guide for quality sizes (Sonarr v5)

TRaSH-Guides now says which size set each Sonarr profile should use, for example the anime sizes for the anime profiles and the series sizes for the rest. The Quality size tab has a new choice at the top of the list, **Follow the guide**, which uses the set the guide names for that profile. The tab shows which set that is, such as "Follow the guide (Anime)".

- **The sizes follow the guide when it changes.** If TRaSH-Guides moves a profile to a different set, the next sync writes the new set's numbers. If you want fixed numbers, pick the series or anime set by name.
- **Profiles that are not from the guide use the series sizes.** A profile you imported or built yourself has no set named for it, so Follow the guide uses the series sizes, and the tab says so.
- **Nothing changes until you choose it.** Off is still the default, and Custom values for a single quality still beat the guide.

This is the guide option the v3.5.0 notes said was still to come.

### New: URL Base in Settings

URL Base can now be set under Settings, not only with the `URL_BASE` environment variable. This helps on platforms whose app template fixes `URL_BASE` and does not let you change it. The new value takes effect after a restart. If `URL_BASE` is set to anything other than `/`, it still wins, and the field in Settings is locked. Thanks @joeyjonko (#100, #101).

**Note:** URL Base now accepts only letters, digits and `- _ . ~`. A base containing other characters, such as `+` or `@`, is now rejected. If that value comes from the `URL_BASE` variable, the container stops at startup with a message that says why.

### Improved

- **See the JSON of your own custom formats.** Your own formats now have a JSON button next to their description, in the Custom Formats tab and in the profile editor, that shows the format in the TRaSH-Guides layout, ready to copy. The TRaSH JSON export now writes the description as `trash_description`, the key the guide files use. Thanks @MaKTaiL (#93).
- **Clone a profile to another instance, even when the name is taken.** If a profile with that name already exists there, you choose between updating it, with a preview first, or giving the copy another name. Editing a sync rule always saves to the profile you opened, and points to Clone for copying it elsewhere.

### Fixed

- **The notification agent dialog fits on shorter screens.** With Apprise or ntfy selected, the form was taller than the window and the Test and Add buttons could not be reached. The form now scrolls inside the dialog, and the buttons stay at the bottom. Dialogs elsewhere in Clonarr also scroll if they outgrow the window. Thanks @alsparks (#103).
- **The custom format editor offers what all your instances support.** The condition lists came from the first instance of each type, so with a Sonarr v4 and a Sonarr v5 the editor showed whichever came first. They now combine every instance, and anything only some of them support is marked, for example "Azerbaijani (only on Sonarr v5)".
- **The image now includes Alpine's latest security updates.** Each build now upgrades the packages that come with the base image, which clears nine high-severity openssl vulnerabilities that container scanners reported.

## v3.5.1

A small fix-only release following v3.5.0.

### Fixed

- **Your own custom formats show their description and score when you add them to a profile.** Applying one of your own formats in the profile editor left the description empty and showed no default score, so there was nothing on screen to tell two of them apart. Thanks @MaKTaiL (#92).
- **Windows stay on screen at the Default and Large UI Scale.** At the two larger scales, anything sized against the browser window grew past it: the custom format editor lost its title and its Save and Cancel buttons, the sidebar lost its Check and Pull footer, and side panels ran off the edge. Thanks @samtheruby (#98).
- **A cloned custom format keeps its category, description and score.** Every clone landed in Custom, whichever of your own categories the original was in, and cloning straight from the modal also dropped the description and every score, so the two buttons in that modal produced different formats. Both now copy the same thing. Thanks @droemmelbert (#97). A clone of a TRaSH-Guides format still starts in Custom, since a guide format has no category of yours to inherit.
- **The warning on an exclusive group is shown once.** Profile Builder printed "only score or enable one of them" right under a group description that already ends with that same sentence.

## v3.5.0

Sonarr v5 moved quality sizes out of Settings and onto each quality profile, which left v5 users unable to sync sizes at all. This release follows that move with a Quality size tab in the profile editor, and carries sizes through Compare, drift detection, sync history and rule export. The profile editor also lets you add your own custom formats and change scores without turning Customize on first, and a long list of reported bugs is fixed.

### Highlights

- **Quality sizes per profile, for Sonarr v5**: pick the TRaSH-Guides series or anime sizes, type your own numbers for single qualities, or save your own set and reuse it on other profiles. Sonarr v4 and Radarr work exactly as before.
- **Compare reads sizes too**: see how a profile's sizes stand against the guide, and what they would become, before you take the profile over as a sync rule.
- **A size changed in Sonarr is noticed**: an edit made directly in Sonarr v5 shows up in the drift check like any other change, and is put back if you have that turned on.
- **Sizes travel with a rule**: exporting a sync rule carries its sizes, and a size set you saved yourself travels with the file.
- **Custom formats and scores without Customize**: add your own formats and change any format's score with Customize off. That button now does one thing, bring in TRaSH-Guides formats the profile does not normally use.
- **A wrong address no longer looks like a successful sync**: Clonarr refuses a redirected request and names the address it was sent to. Thanks @pitmanr2003 (#94).

### New: Quality sizes per profile (Sonarr v5)

Sonarr v5 keeps the minimum, preferred and maximum size of every quality on the profile itself instead of in one shared list, so the Quality Definition tab cannot reach them any more. Profiles on a Sonarr v5 instance now get a Quality size tab in the profile editor.

In it you pick where the sizes come from: off, the TRaSH-Guides series sizes, the anime sizes, or a set you saved yourself. Any single quality can be set to Custom with your own three numbers, and the rest keeps following the set. The table shows what is on the instance now beside what Clonarr will write, so you can see every change before you sync.

A set you save yourself can be reused on other profiles and other instances, and Clonarr will not let you delete a set a rule still points at. Delete one anyway and the rules that used it keep the sizes they had.

Sizes are part of the sync like everything else: they show up in the dry run, in the sync summary, and in the sync history, which records the set that was used and the sizes that were written.

Note on naming: this is quality sizes per profile on Sonarr v5, not a guide option. Sonarr v5 is expected to let a profile name a guide size set, and the TRaSH-Guides change that would publish those values is still open, so there is no "guide" source yet. When those values land, it becomes one more entry in the picker.

### New: Custom formats and scores without Customize

Your own custom formats can always be added to a profile, and any format's score can always be changed, with Customize off. "Customize this profile" now covers only the two things it really unlocks: bringing in TRaSH-Guides formats that do not belong to this profile, and excluding formats the profile includes. The editor also remembers whether you turned Customize on, per sync rule.

### Improved

- Compare is renamed Import & Compare, and makes it clearer that you can take an existing Sonarr or Radarr profile over as a sync rule.
- Sidebar sections can be pinned open, and the app picker no longer highlights on pages that are not tied to one app.
- The browser Back button closes the profile editor, with a guard if you have unsaved changes.
- Check for updates now follows your "What to check for" choices, so a default install no longer checks for changes made in your Arr unless you asked for that.
- A failed naming check is reported instead of passing silently, and an address that answers with a web page is recognised by its body rather than its content type.
- Saving an instance never stalls on a name that does not resolve.

### Fixed

- Saving an instance replaced everything Clonarr keeps about it, so correcting a URL or renaming an instance reset the list of custom formats Clonarr manages there, the drift fingerprints, and the auto-sync pause flag. A paused instance quietly resumed. Only the fields on the form are written now.
- Sonarr or Radarr on an address that answers with a redirect: Clonarr followed the redirect, which turns a write into a read. Custom formats were reported as updated without anything being written, and creating one failed with a confusing error about a list where one format was expected. A redirected request is now refused, and the error names the address it was sent to, so Test points you at the right one. Thanks @pitmanr2003 (#94).
- A format group where you pick one option, such as Golden Rule, lost your pick when you reopened the rule, and the next sync set the format you had picked to 0.
- The Scoring Sandbox ignored the open Score Editor for titles parsed afterwards, so a format you had just added or rescored did not count. Imported score configs had the same problem. Thanks @TotAnon (#83).
- Create in the New Quality Group dialog did nothing. Thanks @hifanx (#87).
- Edit & Sync from Import & Compare replaced the Arr profile's quality groups and order with the guide's. Thanks @hifanx (#87).
- Pinned sidebar sections were forgotten after a reload. Thanks @Asinin3 (#70).
- The profile editor needed two Back presses to close.
- Test checked the saved address instead of the one you had just typed, refused localhost, and gave an unhelpful error when the address returned a web page. Thanks @mtakemoto (#77).
- Compare reversed the quality order for Radarr and reported quality order drift that was not there. Thanks @MaKTaiL (#76).
- A quality size with an empty maximum or preferred value read as 0 instead of Unlimited. Thanks @fatSquirrel42 (#88).
- When Sonarr or Radarr answers with an internal error, Clonarr now says so and keeps the rule enabled instead of turning the rule off and showing a fragment of the raw response.
- Scores in Profile overview sat left of their column and had lost their green and red colouring.
- Settings: even indentation for the TRaSH-Guides update rows, and messages point at the settings paths as they are now.

## v3.4.0

This release adds a Release Title Generator that builds test releases straight from a profile, portable sync-rule import and export so you can move a rule between Clonarr installs, support for Sonarr and Radarr behind HTTP Basic Auth, and drift detection for quality ordering and grouping. The Scoring Sandbox is faster and clearer, and profile browsing gets a redesign.

### Highlights

- **Release Title Generator**: generate candidate release titles from a profile's Custom Formats in the Scoring Sandbox, so you can see what matches and how it scores without pasting titles. (Inspired by btTeddy.)
- **Portable sync rules**: export a sync rule as one file and import it on another Clonarr, custom formats and all.
- **Score against your Clonarr rules**: the Scoring Sandbox scores releases against your own sync rules, so every Custom Format is recognised correctly.
- **Faster Sandbox**: large lists parse in parallel with one progress-and-cancel step, and offline instances are handled gracefully.
- **HTTP Basic Auth**: connect to a Sonarr or Radarr behind HTTP Basic Auth (for example a reverse proxy). Thanks @arjunrn (#73).
- **More drift detection**: clonarr now notices when quality ordering or grouping changed in your Arr, and names what changed. Thanks @MaKTaiL (#74).
- **Redesigned profile browsing**: cards show the resolutions, sources, audio, and HDR a profile accepts, with a tighter filter row.

### New: Release Title Generator

In the Scoring Sandbox you can generate release titles directly from a profile instead of pasting real releases. Clonarr builds realistic candidate titles from the profile's Custom Formats, runs them through your Arr, and shows which formats matched and the resulting score, so you can confirm a profile scores the way you expect before syncing. (Inspired by btTeddy's release-name work.)

### New: Portable sync-rule import and export

Export any sync rule as a self-contained Clonarr file capturing the base profile, score overrides, notes, and full custom Custom Format definitions. Import it on another Clonarr and it rebuilds the rule exactly, with Skip, Rename, or Replace options when a custom format name already exists.

### New: HTTP Basic Auth for instances

Connect Clonarr to a Sonarr or Radarr protected by HTTP Basic Auth, such as one behind a reverse proxy that adds a username and password. Thanks to @arjunrn (#73).

### New: Drift detection for quality order and groups

Clonarr already watched your Custom Formats and scores for changes made outside Clonarr. It now also notices when quality ordering or quality grouping changed in your Arr, and names exactly what moved. Thanks to @MaKTaiL (#74).

### Improved

- Profile cards show plain fact pills for the resolutions, sources, audio, and HDR a profile accepts, and the Add Profiles filter is rebuilt into two compact rows.
- Settings and About carry Clonarr's own identity, making clear these are app-wide settings rather than per instance.
- Profile settings show on-hover help (Min score, Min upgrade, Cutoff score, Upgrades, Cutoff quality). (#71)
- The Sync Rules change tooltip names the settings a rule changes, including whether upgrades were turned on or off, instead of a generic count. (#68)

### Fixed

- Quality group rename: you can now click into the name and select text instead of starting a drag. (#69)
- Profile editor: the TRaSH-Guides JSON link now points to the correct file for every Custom Format.
- Profile editor: with descriptions hidden, the score field for single-format groups lines up with every other row.
- Collapsed sidebar: the section flyout no longer lands too low at larger interface scales.

## v3.3.0

You can now run clonarr fully offline from a local TRaSH-Guides folder, keep your naming format in sync automatically, and the TRaSH update notification only fires when something you care about actually changed. The Profile Editor gains a Combined view, the Scoring Sandbox handles large paste lists smoothly, and browsing and managing profiles is clearer end to end.

### Highlights

- **Local source mode**: point clonarr at a local TRaSH-Guides folder and skip git entirely.
- **Naming auto-sync**: keep your file/folder naming format aligned with TRaSH, per field, with drift detection and one-click rollback.
- **Smarter update notifications**: only get notified when Custom Formats, quality, or naming actually changed, with a direct compare link.
- **Combined profile view**: see a profile's default groups and your additional groups together in one list.
- **Clearer profile browsing**: cards show the full quality range a profile accepts, with filters for resolution, source, audio, and HDR.
- **Renamed tabs**: Add Profiles (browse and add) and Manage Profiles (edit what is in use).
- **Automatic config backups**: clonarr keeps a rotating backup of your configuration for you.

### New: Local source mode

Run clonarr against a TRaSH-Guides folder on disk instead of pulling from git. Turn it on under Settings, point it at your folder, and clonarr loads Custom Formats, qualities, and naming straight from there. Useful for air-gapped setups, custom forks, or pinning to an exact local copy. In Local mode the git-specific actions are hidden and "Update" reads "Sync" so the buttons match what actually happens.

### New: Naming auto-sync

Keep your Radarr/Sonarr file and folder naming format in step with TRaSH-Guides, one field at a time. Pick which naming fields clonarr manages, and it detects two things: when TRaSH publishes a new recommended format (update available) and when something changed your Arr naming behind clonarr's back (drift). Each field keeps a change history with the old and new value, and you can roll a field back. Optional notifications tell you when a change is found or applied.

### New: Combined and Split profile view

The Profile Editor and Profile Overview gain a Combined / Split toggle. Combined folds your additional groups into the matching TRaSH categories so you read one organized list; Split keeps the classic separate sections. A subtle per-group note marks which groups are your additions.

### New: Automatic config backups

clonarr now keeps a rotating backup of its configuration file on its own. If a bad edit or an unexpected restart ever corrupts your setup, your instances, sync rules, and settings can be recovered from the most recent good copy. No setup required, it just runs.

### Improved: TRaSH update notifications

The "TRaSH-Guides updated" notification is now precise:

- It only fires when the pull actually changed Custom Formats, quality definitions, or naming. Documentation-only or housekeeping updates upstream no longer ping you.
- It includes a direct GitHub compare link so you can see exactly what changed.
- The body is grouped by what changed (Custom Formats and scoring, the sync contract, and so on), with each line linking to its pull request.

### Improved: Scoring Sandbox

- **Handles large paste lists.** The results table now loads lazily and only renders rows in view, so pasting thousands of release titles stays smooth. Large pastes are parsed in chunks and the old practical limit is lifted.
- **Sort toggle.** Switch the results between grab order and pure score.
- **Simplify names on paste.** Optionally collapse pasted titles to a clean form (for example Movie.2026 / Series).
- **Per-field reset** in the Score Editor, and you can **share or import** a Score Editor configuration.

### Improved: Browsing and managing profiles

- **Cards show the real range.** A profile card now shows the full span it accepts, both resolution (for example 2160p down to 480p) and source quality (for example Remux down to SDTV), instead of only the top target. A wide-range profile no longer looks like a pure 4K remux profile.
- **Filters.** Filter the profile list by resolution, source, audio (lossless or lossy), and HDR. An Advanced view opens the full set, including the less common resolutions and sources. Every filter only shows values that actually exist in your profiles.
- **Clearer in-use badge.** The "in use" mark on a card lists each instance with the profile name you gave it in Arr and its Arr profile id. Click it to jump straight to that profile in Manage Profiles, already filtered.
- **Renamed tabs.** TRaSH Profiles is now Add Profiles, and Sync Rules is now Manage Profiles, so it is obvious where you add a profile versus where you edit one already in use. Manage Profiles also gains filter pills to narrow the list to a single profile.
- **Quality Definitions toggle.** The per-quality Auto / Custom control is now an obvious two-option switch instead of a single label that was easy to miss.
- **Action buttons stand out.** The edit, update, clone, and remove actions on Manage Profiles are color-coded under a new Actions heading, so it is clear they are buttons.

### Improved: Offline instances are handled gracefully

When an Arr instance is offline, the Backup view, Manage Profiles, and the Profile Editor now stay readable and tell you the instance is unreachable, instead of throwing errors or showing blank panels. Your rules are never removed just because an instance is temporarily down.

### Fixed

- **TRaSH branches with a slash in the name now sync (Issue #51).** Pointing a sync at a branch like `feature/my-formats` failed to fetch. clonarr now resolves these correctly.
- **DD and DD+ Custom Formats no longer collide.** A Custom Format whose name ends in "+" (such as DD+) could overwrite the matching non-plus format on disk. Filenames now preserve the "+".
- **No more phantom "TRaSH-Guides updated" notices.** A difference in how commit hashes were compared could report an update when nothing had changed. The comparison is now consistent.
- **Profile Editor stops flickering.** The background instance check no longer redraws the open Profile Editor on every poll.
- **Add-agent type dropdown shows the right selection on first open** in notification settings.

## v3.2.1

A small follow-up to v3.2.0: a cleaner layout for single-format groups (such as several HDR groups) in the Profile Editor, plus three fixes to how sync results and scores are shown.

### Improved: Single-format group rows match the rest of the list

Groups that contain just one Custom Format (for example several HDR groups) used to render as a separate boxed row with the description cramped onto the colored background. They now use the same layout as every other CF row, so the name, description, and score line up across the whole list.

### Fixed

- **"No changes" message after a sync that did change something.** Adding a Custom Format that was not yet on the Arr profile updated the profile correctly but reported "No changes". The summary now lists the added format.
- **A turned-off Custom Format no longer leaves a stray custom score behind.** Turning a CF off correctly removed it from Arr, but the Sync Rules pill, the editor header, and the diff kept showing a custom score for it. They now clear.
- **A Custom Format you just switched on stays on.** Re-running a per-rule Sync right after enabling a default-on CF could switch it back off. The editor now treats your saved rule as the source of truth.

## v3.2.0

CF descriptions move inline beside the name in the Profile Editor and Profile Overview, sidebar section labels open a parent view that renders every group under them, the customizations counter finally sees CFs excluded via group-off toggle, and a stack of TRaSH description rendering fixes lands.

### New: Inline CF descriptions in the editor tabs

CF rows in Profile Editor and Profile Overview now show the description beside the name, matching the Custom Formats Browse layout. A Hide / Show descriptions toggle on the tab bar collapses back to the compact name-plus-score view; preference is remembered per browser and applies to both tabs at once.

### New: Section-label parent navigation

Click a TRaSH section label like Audio or HDR Formats in the Profile Editor sidebar and the main pane renders every group under it at once, matching the parent-click behavior Custom Formats Browse already had. Drilling into a specific child still focuses on one group like before.

### Improved: TRaSH description rendering

Four markdown patterns that used to leak into rendered descriptions are now stripped cleanly:

- "!!! note" admonition headers used to show as literal text (ATMOS undefined).
- Markdown image syntax used to render as broken anchor stubs prefixed with "!" (IMAX Enhanced showed five).
- Inline-code backticks used to survive in the prose (German DL).
- Bullet lists collapsed into one running paragraph (Special Edition's Director's Cut / Extended Cut list).

### Fixed

- **Customizations counter sees disabled-group exclusions.** Turn off a default-on group like Streaming Services General and the Sync Rules pill said "18 excluded CFs" while the editor header read "0 customizations" and the Diffs view said nothing was customized. Three different answers for the same rule. The editor now matches the Sync Rules pill, and the Diffs view shows a Re-enable row for the disabled group.
- **CF description column stays readable when a row is dimmed.** Off rows used to dim the description too, which made it hard to read what an off CF was about while scanning to decide whether to turn it on.

## v3.1.0

Two major additions on top of v3.0.0: the new Custom Formats "In use" sub-tab that catalogues every CF on each Arr instance, and the "+ Add to Arr" button can now drop a CF straight into a sync rule's profile. Plus the v3.0.0 bug-fixes that landed during soak.

### Highlights

- New Custom Formats "In use" sub-tab with Managed and Unmanaged views, per-CF drift detection, and one-click adopt for unmanaged CFs.
- "+ Add to Arr" can target a sync rule profile, not just the instance.
- Sortable columns on the In use table (Name, Category, Used in, Status, Last sync).
- Sticky toolbars on Browse and In use so actions stay reachable while scrolling.
- Sandbox export gets per-section toggles and a Hide failed filter.

### New: Custom Formats "In use" sub-tab

Per-CF status view for every Custom Format clonarr touches on your Arr instances. Replaces guessing which CFs are deployed where with one scannable table per instance.

Toggle between **Managed** (CFs clonarr owns via a sync rule or the "+ Add" button) and **Unmanaged** (everything else on Arr). Each Managed row reports In sync, Update available, Arr drift, or both. Recognised Unmanaged CFs (whose name matches the TRaSH catalog or your own customs) get drift detection too, plus a **Manage** button to adopt them into clonarr without modifying the Arr side. Truly unknown CFs get an **Import** button that reads the spec into your custom catalog. clonarr never writes to an unmanaged CF without an explicit click.

### New: "+ Add to Arr" can push to a profile

The "+" button on each Browse row now offers two targets:

- **Arr instance only** pushes the CF entity to the chosen instance without touching any profile. Same as before.
- **A profile on this instance** appends the CF to a sync rule's selected CFs with a score. The profile picker filters out profiles that already manage the CF, the score auto-fills from the TRaSH-context recommended value, and the action row mirrors the Profile Editor's Apply / Apply & Sync pair.

Both targets get clear empty-state info cards when the action would be a no-op. If a CF is already on the selected instance (Arr-only mode) or already in every sync rule on the instance (profile mode), the modal swaps the picker for a card pointing you to the right next step.

### New: Sortable In use columns

Click any column header (Name, Category, Used in, Status, Last sync) to sort ascending; click again for descending; once more to reset. Status sorts by urgency (Update + drift first, then drift, then update, then in sync). Lets you find drifted CFs or the most-recently-changed ones without hunting.

### Improved: Browse and In use stay reachable while scrolling

Action toolbars are now sticky on both Custom Formats sub-tabs. The Description / Conditions toggle, search, Expand all, Create, Import (Browse) and the Managed / Unmanaged toggle plus instance filter (In use) stay pinned at the top of the scroll area no matter how far down the list you are.

### Improved: Custom Formats Browse polish

- **Description / Conditions toggle restored** on the Browse toolbar, alongside the click-to-expand conditions panel that landed in v3.0.0.
- **Rename indicator** beside each CF name when `includeCustomFormatWhenRenaming` is on, so you can scan a category and see which CFs append their name to renamed files.
- **Custom and rename badges** restyled into a right-anchored cluster so they stay at a stable position across rows regardless of name length.

### Improved: Added directly rows read cleaner

CFs you pushed via the "+ Add to Arr" button now share the same status vocabulary as in-profile CFs (In sync, Arr drift, Update, Update + drift). The "Added directly" classification moves into the row's tooltip so the Status column is consistent across all Managed rows. Last sync shows the actual push date instead of "never".

### Improved: Scoring Sandbox export

The Sandbox export gets two toggles, **Score** and **CF Breakdown**, so you can pick what to copy without editing the output afterwards. Plus a **Hide failed** filter that trims the export to only releases that actually scored.

### Changed

- **Unmanaged sub-tab description** rewritten in plain language. Drops the name-check of a peer tool and explains what the Manage button does.

### Fixed

- **Dry-run preview no longer shows ghost "General" changes for saved overrides.** When the Arr profile already matched your override, the dry-run preview was listing the override as a pending change. Now the customisation summary only contributes to the dry-run when you are creating a new profile.
- **Sonarr profile overview no longer crashes when two CF groups share a suffix.** Two groups ending in the same word (e.g. both ending in "Standard") collided on Alpine's `x-for` key and blanked the page. Now keyed by index so duplicates render cleanly.
- **Language Custom Format links resolve to the right page.** CFs with one name but a different filename stem (like `french-vfq.json` for "VFQ") previously linked to a 404. Both the TRaSH-Guides docs link and the JSON link now use the filename.
- **Sync Rules action buttons stay reachable on narrow viewports.** The instance card overflow used to hide Edit / Sync now / Delete buttons when the window was narrow. Switched to horizontal scroll so the actions are always within reach.
- **CF name tooltip anchors to your cursor.** Previously the tooltip would land far from the CF name on wide rows; now it appears next to where you point.

## v3.0.0

Ground-up UI redesign and a stack of new features on top. Config and data carry over from v2.5.9 with no manual migration.

### Highlights

- Persistent sidebar nav (or top bar if you prefer), app-themed banner, dark and light themes.
- Custom Formats tab rebuilt with hierarchical Browse and inline condition pills.
- Three auto-sync modes: Apply automatically, Just notify me, or Wait before applying with a delay you choose.
- Arr drift detection: get notified when something edits a synced profile directly in Radarr or Sonarr.
- Notes per sync rule, sync-rule clone across instances, per-instance auto-sync pause.
- One-click push of any CF to an Arr instance, without touching profiles.
- Scoring Sandbox state persists to disk and survives browser clears.

### New

#### The new look

**Persistent sidebar nav with three groups.** Library (Profiles, Custom Formats, Media Management), Tools (Maintenance, Advanced), and App (Notifications, Display, Security, Instances). Switch to a top bar under Settings then Display if you prefer.

**App-themed banner above the main pane.** Always tells you which app (Radarr / Sonarr / Clonarr global) and which page you are on, themed in the app's colour, so you cannot get lost when switching context.

**Dark and light themes.** Pick one under Display, or follow your OS. Both tuned for AAA contrast.

**Browser back and forward.** Every section and sub-tab has its own URL, so bookmarks land on specific views and history works as expected.

#### Custom Formats

**Hierarchical Browse with category sidebar.** TRaSH CFs grouped under their cf-group categories; your own customs sit under a Custom parent. Replaces the flat scroll list that got unwieldy past ~150 CFs.

**Inline condition pills on every row.** See what a CF actually matches without opening it. Green pills are required matches, red pills are exclusions.

**CF descriptions and TRaSH-Guides links on hover.** TRaSH-provided text rendered with markdown, plus links to the guide page and the JSON on GitHub.

**Clone any CF as a starting point for your own.** Clone button next to every row makes a copy ready to tweak. Name-collision check prevents shadowing an existing CF.

**Rewritten CF editor.** Wide modal with sidebar tabs (General, Conditions, TRaSH dev fields behind a toggle). Each condition is its own card with labelled fields, and the description editor has a markdown toolbar with live preview.

**Default Score on custom CFs.** Set the score the CF should apply by default when added to a profile, instead of starting at 0 every time.

**Organise custom CFs under your own categories.** Pick Custom, one of the presets, or type a new category. Your categories nest under a single Custom parent in the sidebar.

**Push a CF to an Arr instance with one click.** "+" button on every Browse row adds the CF to the chosen instance without touching profiles. Use it to stage CFs before the next sync or for ad-hoc Scoring Sandbox testing.

#### Sync Rules

**Per-instance cards instead of a flat table.** Each Radarr or Sonarr instance gets its own card with a colour-themed header, so you can tell rules apart even when you have several of the same type (Radarr-main vs Radarr-4K).

**Status pills with one-click resolution.** Each rule shows In sync, Updates available, Arr drift, or Failed. Click an actionable pill to open a Quick action modal that lists the affected items plus a one-click fix (Re-sync, Apply updates, Sync now).

**Notes per sync rule.** Markdown field on each profile for documenting why you set things up a certain way or linking to discussions. Shows up as a hover-tooltip beside the Arr profile name on the Sync Rules table.

**Clone a sync rule into a different instance.** Pick the destination from the picker; clonarr copies the synced TRaSH profile plus all your customisations into a new rule. Useful for Radarr-main to Radarr-4K without redoing the work.

**Per-instance auto-sync pause.** Previously a global flag; now you can pause one instance without affecting the others.

**Sync history shows more detail per event.** Each row carries a trigger chip (Manual, TRaSH update, Arr drift, Restore, Rollback, Delayed apply). Commit pills link to the upstream TRaSH commits driving each CF change, and per-condition diffs show exactly what was added or removed.

#### Compare

**Reorganised into a sub-nav.** Overview, Optional, General, Qualities, All Diffs, Wrong score, Additional CFs, Missing, All Active. Each pane has a one-line plain-language description so you can pick the right view without clicking through every tab.

**Exclusive groups only show the variant you picked.** Golden Rule, Miscellaneous Standard, and SQP groups now display only the HD or UHD variant that actually applies. Previously Compare would suggest you were missing the variant you had explicitly opted out of.

#### Auto-sync

**Three modes for what should happen when TRaSH updates land.** Pick how hands-on you want clonarr to be:

- **Apply automatically** (default) syncs the change to Arr right away.
- **Just notify me** sends a notification (Discord, NTFY, Apprise) and shows an "updates available" badge so you can review and apply when ready.
- **Wait before applying** detects now, applies after a per-profile delay you choose (minutes, hours, days). Useful for a controlled apply window, e.g. "wait 7 days so TRaSH spots any regression first".

**Arr drift detection.** clonarr now also detects when someone (or another tool like Recyclarr) edits a synced profile directly in Radarr or Sonarr. Adds an "Arr drift" badge on the affected Sync Rules row and fires "Arr drift detected" and "Arr drift resolved" notifications. Toggle TRaSH-upstream detection and Arr drift detection independently.

**Check button runs both detections in one click.** Surfaces pending TRaSH updates and Arr-side drift in one pass.

#### Scoring Sandbox

**State persists to disk.** Release titles and named score sets move from browser localStorage to `/config/sandbox/{radarr,sonarr}.json`, so they survive browser clears, sync across browsers, and back up with the rest of your config.

**Shareable by pasting the file.** The JSON is slim. Open it in an editor or paste it into a teammate's Bulk paste box and they get the same test releases. Bulk paste detects JSON automatically. Plain text one-title-per-line still works.

**Automatic migration from localStorage on first load.** The localStorage cache stays as an emergency backup.

**Prompts to push a CF to Arr before scoring.** When you pick a CF in the Sandbox picker that does not yet exist on the selected instance, closing the picker prompts to push it first, so the sandbox can actually score against it.

#### TRaSH Profile Discovery

**Auto-description per profile.** Each profile on the TRaSH Profiles tab shows a short summary line (resolution, source, size hint, audio fallback). Pulled live from TRaSH-Guides JSON. Helps you pick a profile without opening the editor.

**SQP profiles surface TRaSH-Guides' verbatim disclaimer** plus a link to TRaSH's Discord guide on size prerequisites, so you do not accidentally sync an SQP profile without understanding the storage budget it needs.

**Filter chips** for category (Standard, SQP, Anime, etc.) and features (HDR, DV, multi-audio).

**"In use" badge per profile.** Tells you which profiles already have sync rules, with a hover-tooltip listing the instances, so you do not create a duplicate.

#### Maintenance

**Find unused Quality Profiles.** Scans each Arr instance for quality profiles not referenced anywhere (no movies, series, import lists, or collections) so you can clean them out safely. Click a profile for the per-axis breakdown.

**Restore TRaSH Data.** Reset button under Settings then TRaSH Guides wipes the cached trash-guides repo and forces a fresh clone on the next Pull. Your config, profiles, and custom CFs are not touched.

#### Other

**No-instance banner on first-run** points new users straight to Settings then Instances. Disappears once you add one.

**Unsaved-changes guard.** Switching pages, switching apps, or reloading with unsaved edits in the profile editor now prompts before discarding. Resolves issue #52 (@xopez).

**CIDR ranges in `TRUSTED_PROXIES`.** Set `TRUSTED_PROXIES=172.18.0.0/24` to trust an entire Docker subnet, instead of listing every container IP. Hostnames and literal IPs still work.

**Homepage dashboard widget.** New read-only `GET /api/widget/summary` endpoint returns instance counts, sync-rule counts, per-app profile lists, next pull time, and next sync time. Surface clonarr status on a [gethomepage](https://gethomepage.dev) dashboard with the paste-ready config in [`docs/homepage-widget.md`](docs/homepage-widget.md).

### Changed

**Profile Sync renamed to Auto-sync.** Same engine, plainer name. The three-mode model lives under Settings then Auto-sync.

**Auto Sync Schedule removed.** The old fixed-interval force-resync is gone; Arr drift detection plus Apply automatically does the same job more precisely. If you had Auto Sync Schedule on, the upgrade turns on Arr drift detection so your profiles stay in sync. No action needed.

### Contributors

- **@xopez** — PR #53 (GitHub issue templates) and Issue #52 (unsaved-changes guard).


## v2.5.9

### Fixed

- **Toast notifications stack consistently again.** A 110-character
  threshold introduced in v2.5.7's toast manager could flip Sync All
  toasts between compact and full-width modes based on tiny text-length
  differences (a single extra digit in a profile id was enough), and
  the compact mode itself had a flexbox bug that laid out title and
  message side-by-side. Switched to a line-count trigger so the mode
  follows structure (1-2 profile syncs stay compact, 3+ profiles go
  full-width) and removed the flex layout entirely so multi-line
  toasts stack vertically as expected.

## v2.5.8

### Opt-outs persist across TRaSH restructures (preventive)

Fixed save paths that could lose deactivated CFs when TRaSH moves a CF
between direct profile inclusion and cf-groups. Mostly preventive;
existing profiles and rules keep working as before.

### Fixed

- **Profile Builder export — Golden Rule group includes follow the variant
  you picked.** Previously, exporting a custom profile and viewing "Show
  group includes" could list both `[Optional] Golden Rule HD` AND `[Optional]
  Golden Rule UHD` even when you'd picked just one in the variant dropdown.
  Following both blocks x265 content twice. Now the export respects the
  variant choice; if no variant was picked, it infers from the profile's
  allowed quality items (UHD-only profile → only UHD, HD-only → only HD,
  Alternative-style profile allowing both → keep both). Same logic for
  the Miscellaneous Standard / SQP variant pair. Only affects Profile
  Builder users; regular Profile Sync flows are unaffected.

## v2.5.7

### Scheduled pull intervals (PR #46 by @ColeSpringer)

You can now schedule TRaSH pulls on a clock — Daily / Weekly / Monthly
at a specific time of day — instead of "every X hours". The next pull
time is shown in the UI relative to your timezone. Thanks Cole for the
contribution.

### Toast manager (PR #47 by @ColeSpringer)

Notifications now stack and deduplicate sensibly: identical errors
collapse into one toast with a "× 3"-style repeat counter, hovering
pauses the auto-dismiss timer, and a max of three are visible at once
(the rest queue). Errors and warnings get a louder ARIA role so screen
readers announce them properly. Thanks Cole.

### Reset TRaSH Data (PR #48 by @ColeSpringer)

New **Reset** button in Settings → TRaSH Guides wipes the cached
trash-guides repo and forces a fresh clone on the next Pull. Useful
when the cache gets stuck. Your config, profiles, and custom CFs are
not touched. Thanks Cole.

### Deleted custom CFs no longer linger

When you delete a custom CF, it now disappears from sync rules
automatically on the next sync — no more "ghost" entries pointing at
CFs that no longer exist. Your sync rules stay clean.

### CF Customizations card

The Profile Sync editor used to show "Overridden Scores" and
"Additional CFs" as two separate cards. They're now one **CF
Customizations** card, hybrid-laid-out: when a CF Group has one
customization it shows as a flat row, when it has two or more they
collapse into a group card. Each row is color-coded by category so
you can scan at a glance.

### Auto-sync, friendlier and more resilient

- Auto-sync **no longer runs at container restart** — first sync
  happens on the next scheduled trigger, so a routine update doesn't
  spam Discord with a notification per rule.
- When an Arr instance briefly drops off the network, clonarr now
  **retries with backoff** (up to 30 min) and sends **one notification
  per instance** instead of one per rule.
- New **Auto-sync Schedule** (Settings) lets you force-resync
  everything on a clock, independent of the pull schedule. Default
  off — useful for catching CF drift when TRaSH hasn't changed.
- **Plain-language error messages** on the rule card and in Discord /
  NTFY / Apprise. No more raw Go stack-text in notifications.

### Sync All / per-rule Sync Now

Both check Arr is reachable **before** queuing 20 sync attempts. If
it isn't, you get one "Radarr is not reachable" toast instead of 20
generic "Failed to build sync plan" errors.

### Compare tab redesigned

Compare is now a read-only diff between your Arr profile and the TRaSH
profile. To act on it, click **Edit &amp; Sync →** — opens the
standard profile editor with the differences pre-loaded as overrides.
Same code path as Profile Sync, so same intent always produces the
same result.

### Editor improvements

- **Reset to Profile Defaults** now also resets CF Groups (was leaving
  toggled-on optional groups and per-CF picks untouched).
- **Sync Profile** preview list scrolls inside the modal frame so the
  Apply / Dry Run / Cancel buttons stay visible with long change
  lists.

### Save without syncing

The rule editor (Profiles tab → Edit pencil) has a third button next
to Save &amp; Sync: **Save**. Saves your changes to the rule without
pushing them to Radarr/Sonarr. The next Sync All, per-rule Sync Now,
or scheduled Auto-Sync picks them up.

Rules with saved-but-not-synced edits show a `● unsynced` chip on the
rule card so you can spot the pending ones.

### Polish

- CF category colors refreshed: **Required** is now slate teal,
  **SQP** indigo, **Miscellaneous** iron-blue steel. Other stays the
  neutral grey it was.
- **Clickable commit hashes** in the TRaSH update dropdown — click the
  `prev → new` commit pair to jump straight to the change on GitHub.
  Thanks @xopez for the request.

## v2.5.6

Three small fixes after v2.5.5.

### Fixed

- **Imported Custom Formats no longer bloat your config.** Existing CFs auto-cleaned on first startup after upgrade. — btTeddy
- **Required CFs card padding** in the Profile sync view. — btTeddy
- **Maintenance two-step confirm popups respond to Cancel and Delete again** (e.g. *Delete All Custom Formats → Scan → Delete → confirm*). Only ESC closed them before. — Stupifier

## v2.5.5

A big update: better keyboard and screen-reader support, a redesigned
File Naming page, smarter Scoring Sandbox, simpler Quality editor, and
an important fix that prevents your CF scores from being reset to zero
when TRaSH reorganizes their guides.

Thanks to **@ColeSpringer** for the accessibility work (PR #44) and
the cleanup modal fix (PR #45).

### New

- **Better keyboard and screen-reader support.** You can now navigate
  the whole app with the keyboard, and assistive tech sees proper
  labels and roles throughout. (PR #44 by Cole)

- **File Naming page redesigned.** Each section (Movie / Episode /
  Folder etc.) now has its own Plex / Emby / Jellyfin tabs, schemes
  collapse into clean cards, and the Compare modal can apply changes
  straight from the comparison.

- **Scoring Sandbox is smarter.**
  - Releases sort the way Sonarr/Radarr actually pick them — quality
    first, score within quality. PASS/FAIL is shown clearly.
  - Search and bulk parse can now handle up to 1000 releases at a
    time (was 200).
  - Prowlarr search has a 2-minute cooldown so you don't hammer your
    indexers.
  - When a release matches lots of CFs, the list collapses with
    click-to-expand instead of stretching the row.
  - The Clear button is now red, asks for confirmation, and properly
    resets active filters.

- **Quality editor is simpler.** The separate "Edit Groups" mode is
  gone — drag-to-merge, click-to-expand, rename, and delete work all
  the time. You can also drag items within or between groups. The
  editor inside Profile Builder now opens as a popup, like it does
  in Profile Detail.

### Fixed

- **Important: TRaSH guide restructures no longer reset your CF
  scores.** When TRaSH reorganizes their guides — for example the
  May 8 change that moved 9 Custom Formats out of every French
  profile into a new "Unwanted Formats French" group — Clonarr now
  recognizes the move and keeps your sync state intact. Before this
  fix, those 9 CFs were silently reset to a score of 0 in your
  Radarr/Sonarr profile, letting through low-quality releases you
  had previously blocked. Your custom score overrides and any extra
  CFs you've added are preserved going forward.

  **Already affected by the May 8 reset?** If you saw the "9 scores
  reset to 0" notification on your French profiles before upgrading,
  the auto-recovery does not kick in retroactively (the broken sync
  already wrote the new commit hash to the rule, so a re-pull won't
  re-evaluate). To restore your blocking scores: open each affected
  sync rule (e.g. on Radarr's `[French MULTi.VF] HD Bluray + WEB`),
  toggle the new `[Unwanted] Unwanted Formats French` cf-group ON,
  and click Save & Sync. Your -10000 scores come back via the new
  group. From then on the fix prevents recurrence on future TRaSH
  changes.

- **Streaming Services HD/UHD boost** is now correctly enabled by
  default on WEB-1080p / WEB-2160p / Base Profile — TRaSH marks it
  default-on, but Clonarr was incorrectly disabling it.

- **"Plex Edition Alternative"** is the proper name for the two
  Plex naming schemes that strip the `edition-` prefix. They were
  previously labelled with our own description.

- **Tooltips no longer linger** on screen after clicking a button
  that removes its own row or section.

### Under the hood

- Go toolchain bumped to 1.25.10 (security advisories).

## v2.5.4

A polish-and-fixes release. Light theme support, smarter tooltips, a
big quality-of-life pass on the Profile editor, and a follow-up on
last release's `TRUSTED_PROXIES` hostnames work.

### New

- **Light theme.** A second built-in theme that follows your OS
  setting by default. Switch in Settings → Display, or pick System
  to match your OS. Cross-browser parity fixes baked in.

- **Quality items always reorderable.** Drag-and-drop to change the
  order of qualities in a profile no longer requires opening Edit
  Groups first. Drop on a gap reorders; drop on another row still
  needs Edit Groups (that's the merge-into-group action).

### Changed

- **Profile Detail "Customize" toggle.** One global toggle replaces
  the per-section "Hide overrides" toggles. Off = clean
  "All values follow profile defaults" view; On = full editor with
  all override controls visible. Auto-on if you've already saved
  overrides on the rule.

- **Tooltips.** Switched from native browser tooltips to a custom
  system that flips around viewport edges so long messages no longer
  get cut off at the screen edge. Also positions correctly when
  you've set a non-100% UI Scale in your browser.

- **"Additional Custom Formats" picker** (renamed from "Extra").
  Card design now matches the Groups section, CFs you've added
  group by source (mirroring how you picked them), and stay visible
  with an orange highlight after Add.

- **Sync log entries** show how many overrides and score-overrides
  were applied per sync — easier to see at a glance what changed.

- **TRaSH pull operations** log a per-app diff summary after each
  pull (CFs added/removed, profiles added/removed, naming changes,
  quality size changes). First place to look when something behaves
  differently after a pull.

### Fixed

- **`TRUSTED_PROXIES` with hostnames in docker-compose.** Follow-up
  to v2.5.3's hostname support: setups where docker-compose service
  names weren't resolving from inside the Clonarr container now work.
  Closes the docker-compose half of #40.

- **Instance Test no longer rejects DNS hostnames** that resolve
  to a mix of routable and non-routable IPs — common with Tailscale
  and dual-stack setups. The check now requires *all* resolved IPs
  to be blocked before refusing.

- **Quality "phantom overrides".** Just opening the Edit Quality
  modal no longer persists a Quality override on the sync rule.
  An override is now only saved when you actually change something.

- **Naming page example labels.** "Movie:" no longer shows up in
  Sonarr's Episode / Series / Season sections — each section uses
  its own example label.

- **Dark theme legibility.** Muted labels are easier to read now,
  especially in the Profile editor and sync history.

### Under the hood

- **Internal UI code reorganized** into smaller, easier-to-maintain
  pieces. No user-facing change — sets the foundation for future
  UI work.

### Credit

Thanks again to [@ColeSpringer](https://github.com/ColeSpringer) for
PR #41 (UI modularization), PR #42 (light theme + cross-browser
parity), and PR #43 (DNS hostname fix). Big help across this release.

## v2.5.3

Scoring Sandbox overhaul, hostname-friendly `TRUSTED_PROXIES`, plus a
handful of sync fixes — a couple of which change behaviour you might
notice.

### New

- **Score Sets in the Scoring Sandbox.** Save a chosen group of
  scored releases under a name and switch between sets later. The
  table filters to the active set so you can re-test the same group
  against profile changes without losing it. Add to existing, remove
  rows, or rename — releases stay in your results either way.

- **The sandbox now mirrors how Sonarr/Radarr actually pick
  releases.** Sort by Score puts a higher allowed quality first
  even at a lower score (Quality trumps Score, per TRaSH).
  Qualities grouped together (e.g. `Bluray-1080p / WEB-DL-1080p /
  WEBRip-1080p`) tie on rank and break on score. PASS/FAIL flags
  releases whose quality isn't in your profile — Arr would reject
  them anyway. Hover the pill or quality cell for the reason.

- **Hostname-friendly `TRUSTED_PROXIES`.** Use container names
  instead of IPs, e.g. `TRUSTED_PROXIES=proxy` for a compose service
  called `proxy`. Hostnames are re-resolved every minute so a proxy
  container restart with a new IP is picked up automatically.
  Closes #40.

### Changed

- **Sync rules auto-disable when Arr rejects them.** A sync that
  fails because Arr returns a clear configuration error
  (HTTP 400 / 409 / 422) now disables the rule and surfaces the
  reason — no more silent retry-loop. Transient errors (5xx,
  network, timeouts) leave the rule alone. Re-enable manually after
  fixing the issue.

- **Sync All uses your current rule overrides.** Previously it
  could pick up overrides from an older sync-history entry. If you
  changed overrides on a rule and hadn't run an individual sync
  since, your next Sync All applies the new ones.

- **Apply doesn't overwrite the saved rule when sync fails.** A
  failed sync no longer saves the rejected values back into the
  rule — it stays at its last working state.

### Fixed

- **Min Score validation in the profile editor.** Live tooltip on
  the Min Score field shows the highest score reachable for the
  profile you're configuring; Apply blocks values above the max
  with a clear toast. Min Upgrade Score auto-corrects to 1 if you
  type 0 or negative (Sonarr/Radarr's own rule).

- **Clearer error messages when Arr rejects a sync.** Multi-line
  validation errors collapse to one readable line; the failure
  reason shows up on the rule and in sync history.

### Under the hood

- Debug log redesigned. Each operation gets a tagged ID so related
  lines are easy to grep, with structured traces of CF changes,
  score actions, and apply results.

### Credit

Issue #40 (`TRUSTED_PROXIES` hostnames): [@UnknownSilicon](https://github.com/UnknownSilicon).

## v2.5.2

### Changed
- You can name your custom formats anything — including names
  that match a TRaSH guide CF. A small "guide" badge shows up
  in the editor and import list when names overlap, just so
  you know.

### Fixed
- Quality profile language wasn't syncing back to the default
  (e.g. "Original") if you'd previously overridden it. Re-sync
  the profile and Arr will update.

## v2.5.1

Reverse-proxy subpath hosting, login brute-force protection, and a
fix for the custom-format name conflicts that caused flip-flopping
scores after sync.

### New

- **Run Clonarr under a subpath.** Set `URL_BASE=/clonarr` on the
  container to host it at e.g. `https://your-domain.com/clonarr`
  behind SWAG / Traefik / NPM. Leave empty (default) for normal root
  access. Thanks to [@ColeSpringer](https://github.com/ColeSpringer)
  (PR #39).

- **Login brute-force protection.** 5 failed login attempts from the
  same IP within a minute → blocked until a minute has passed since
  the oldest attempt (HTTP 429 + Retry-After). Same on the setup and
  change-password screens. Failed attempts log the source IP so
  fail2ban can ban at the firewall if you want.

- **Long passwords don't need symbols.** 16+ character passwords skip
  the upper/lower/digit/symbol rule, so `correct horse battery staple`
  passes. Minimum length still 10.

### Bug fixes

- **Custom formats can't share a name with a TRaSH CF anymore.** If
  you'd named a custom CF the same as a TRaSH CF (e.g. your `PCOK` vs
  TRaSH's `PCOK`), every sync flipped the score back and forth — both
  matched the same CF in Radarr/Sonarr. Save now refuses the
  collision with a clear message. Names are case-sensitive (`PCOK`
  and `Pcok` are distinct), matching Radarr/Sonarr's own rule.

  **Already have colliding customs?** Rename them in the CF Editor or
  delete them — existing collisions aren't auto-fixed.

- **"Include in Rename" survives import-from-instance.** Importing a
  custom format from your Radarr/Sonarr always landed with the flag
  off, even when the source had it on. Fixed — re-import to pick it
  up, or toggle manually.

- **Save button no longer freezes after a collision error.** You can
  fix the name and click Save again immediately instead of starting
  over.

### Removed

- **The `!`-prefix workaround is gone.** v2.4 saved your custom CFs
  with a leading `!` so they couldn't collide with TRaSH names.
  v2.5.1's name-collision check above does the same job without
  changing what you type. Your existing `!`-prefixed customs stay as
  they are — nothing renames automatically. Drop the `!` yourself in
  the CF Editor if you want to.

### Credit

`URL_BASE` reverse-proxy support: [@ColeSpringer](https://github.com/ColeSpringer)
(PR #39).

## v2.5.0

Cleaner Settings page. Recyclarr YAML export paused while we verify it.
A new sort field for CF Group Builder.

### Changes

- **Cleaner Settings page.** Removed a few advanced toggles that only
  TRaSH-Guides contributors really needed. Most users won't notice;
  contributors can still get them back if needed.

- **Recyclarr YAML export is paused.** The Recyclarr YAML tab in the
  export modal is hidden while we verify the output against current
  Recyclarr docs. TRaSH JSON export still works for everyone — use that
  for backup or sharing. Importing Recyclarr YAML (paste, .yml file
  upload, include files) is unchanged and works as before.

- **CF Group Builder — new "Group" sort field.** Adds an optional
  number to each CF group that controls its position in the list. Lower
  number sorts higher; same number sorts alphabetically. Optional — leave
  empty for default placement. Once the upstream guide adopts the same
  field, the order updates automatically on next pull.

## v2.4.0

A round of fixes and quality-of-life additions on top of v2.3.0's notification refactor.

### New

- **Pause Auto-Sync toggle** on the TRaSH-sync tab. When you're testing
  or making bulk changes, click pause and clonarr will skip scheduled
  syncs and the sync that runs on container restart. Manual actions
  ("Sync All", per-rule "Sync now", "Save & Sync" from a profile) still
  work. Click resume when you're done.

- **NTFY and Apprise notification agents.** Set them up under Settings
  → Notifications → Add. ntfy works against ntfy.sh out of the box (no
  account needed); Apprise needs your own Apprise API server but then
  fans out to many backends from one config. Both get the same Test
  button + per-severity priority controls as Discord/Gotify/Pushover.

### Bug fixes

- **Custom format names are now case-sensitive throughout.** Previously
  clonarr could match the wrong custom format when two CFs in your Arr
  instance differed only by case (e.g. you'd manually created `720P`
  while TRaSH already synced `720p`). Symptoms: the rule's score
  occasionally landed on the case-different CF, sync history claimed
  it synced the right one. Fixed across sync, compare, restore, and
  cleanup paths.

- **"Hide Overrides" no longer drops your overrides on save.** On the
  General and Quality cards, the toggle previously discarded the
  override values when you clicked Save & Sync in hide mode. Now it
  hides only — values stay safe until you click Reset. While hidden,
  override rows show the current value in orange with a tooltip
  showing the TRaSH default for context.

- **Custom format tooltip no longer cuts off at the bottom of the screen.**
  Long descriptions (Wikipedia-linked streaming services etc.) on small
  viewports now scroll inside the tooltip instead of overflowing.

- **Custom formats now show in their own group in the Add Extra CFs
  picker.** Previously your custom CFs were lumped together with TRaSH
  CFs that don't belong to a TRaSH group, all under "Other". Now you
  get a dedicated "Custom" group below.

- **Quality group members now show in the same order as Radarr/Sonarr.**
  Inside a quality group (e.g. "WEB 1080p" containing WEBDL-1080p +
  WEBRip-1080p), clonarr's order was the reverse of what you'd see in
  the Arr UI. Now they match.

- **Better error message when Arr rejects a CF rename.** When two CFs
  in your Arr instance share a name (case-insensitive), Arr refuses
  the rename with a generic 400. Sync now surfaces a clear message
  explaining what to clean up in Arr.

### Custom Formats

- **Custom CFs you create are now saved with a leading `!`** so they
  can never collide with a TRaSH guides CF of the same name. The CF
  editor shows a live preview as you type ("`PCOK` will be saved as
  `!PCOK`"). Existing custom CFs get prefixed automatically on first
  startup — no action needed from you.

  Heads up: **the first sync after updating may produce a flurry of
  "reset to 0 — no longer in profile" + "added: !X" notifications**
  per affected custom CF, while Arr's old un-prefixed names get
  replaced. One-time. Things settle right after. If you don't want
  the notification storm, click **Pause Auto-Sync** before updating,
  let the migration run, then resume.

- **Custom CF storage refuses duplicate names** for the same Arr type.
  Saving a CF with a name that's already taken returns a clear error
  ("A custom CF named '!PCOK' already exists for radarr") instead of
  silently overwriting on disk.

### Under the hood

- Internal code review pass with five small fixes: better logging on
  migration failures, whitespace-only-name validation, paused-state
  rollback on backend errors, friendlier matching of Arr's name-
  uniqueness errors across version-dependent wording.

- New unit tests covering migration idempotency, prefix enforcement
  edge cases, and error-message matching variants.

### Credit

The v2.3.0 notification framework that NTFY and Apprise are built on
top of is [@ColeSpringer](https://github.com/ColeSpringer)'s work
(PR #32). Closes #31 (NTFY/Apprise feature request from
[@shadow5631](https://github.com/shadow5631)).

## v2.3.0

Notifications were rebuilt under the hood. Existing setups keep working — nothing to reconfigure.

### What you might notice

- **Better error messages** when a test notification fails. Instead of a generic "failed", you get the actual reason (wrong URL, bad token, network unreachable).
- **Discord notifications send in the background** so they don't briefly block a sync or pull while the message is being delivered.
- **Gotify tokens move from the URL into a request header.** Slightly more secure — your token doesn't end up in proxy access logs anymore.
- **Tokens and keys stay masked in more places** (Settings panel, API responses). Helps if you screenshot Settings or share a config dump.

### Why this release exists

Notification code used to be tangled into the auto-sync code, which made adding new notification types a chore. v2.3.0 separates them out so the next release can plug new types in without rewriting the auto-sync. **NTFY and Apprise land in v2.4** as a result.

### Credit

Big thanks to [@ColeSpringer](https://github.com/ColeSpringer) — the entire refactor is his work (PR #32).

## v2.2.10

Profiles imported from Recyclarr YAML now show their custom formats correctly when opened in the Profile Builder. Previously the Builder showed 0 CFs and clicking Save Changes wiped the profile's CFs from disk.

## v2.2.9

When editing a sync rule, Save & Sync now stays locked to the same Arr profile across Dry Run and Cancel clicks. Previously the second Save & Sync flipped to "Create new profile" mode.

## v2.2.8

Fixes a bug from v2.2.6/v2.2.7: turning off a custom format group didn't stick — the group came back on after the next sync. v2.2.8 respects your choices again. What you tick or untick is exactly what gets synced.

Sorry for the rough 24 hours. v2.2.6 and v2.2.7 went out too quickly. Thanks for the reports and patience.

## v2.2.7

Follow-up to v2.2.6. v2.2.6 fixed the missing custom formats (BR-DISK, LQ, AV1, etc.) from reappearing on your profiles after the TRaSH update — but their scores were still being reset to 0, so the CFs were technically there but inactive (not blocking or boosting anything).

v2.2.7 finishes the job. After Force Update + a sync, the CFs come back with the correct scores, and the blocking/scoring behavior actually works again.

If you only upgraded to v2.2.6 and noticed your scores still looked off, this is the patch. Update + sync and you're set.

## v2.2.6

Hotfix for a regression caused by a TRaSH guide update on 2026-04-27.

### Fixed — custom formats that disappeared from profiles after the TRaSH update

TRaSH reorganised how a few common custom formats are linked to profiles. The CFs themselves still exist (BR-DISK, LQ, LQ (Release Title), Extras, AV1, HD/UHD Streaming Boost, Generated Dynamic HDR, Upscaled), but Clonarr didn't follow the new structure and dropped them from your profiles on the next sync. Scores got reset to 0, and the blocking/scoring behavior you expected was gone.

This release teaches Clonarr to follow the new structure, the same way Recyclarr does. Affected profiles include WEB-1080p, WEB-2160p, SQP-3 (Audio), SQP-4 (MA Hybrid), and the German variants — basically any profile where TRaSH attaches an "Unwanted Formats" or "HD/UHD Streaming Boost" group.

**What you do:** Update to v2.2.6 in Unraid (Force Update), then run a sync (Pull, or Sync now on the affected rules). The missing CFs come back with their correct scores. No manual rule editing.

If you saw CFs disappear, your existing files in Radarr/Sonarr aren't broken — only future grabs were affected (until the CFs are re-applied).

## v2.2.5

Two bug fixes and a couple of UX improvements around cleaning up after testing.

### New — Restore deleted profiles

When you delete a profile in Radarr or Sonarr, Clonarr no longer drops its saved settings for that profile. The sync rule shows up as **orphaned** in the History tab (amber row, "orphaned" badge, auto-sync turned off). Two actions:

- **Restore** — recreates the profile in Radarr/Sonarr with all the same custom formats, scores, quality settings and overrides you had. If a profile with that name already exists, you get prompted to use a different name.
- **Remove** — permanently delete the saved settings.

The orphaned row goes away by itself once Restore succeeds.

### Fixed — "Remove sync entry" looked broken

If you'd synced the same profile multiple times, clicking the red X to remove its sync history only removed one of the saved entries. The row reappeared, looking like the delete didn't work. Now one click clears the whole row.

### Fixed — toast spam when bulk-deleting profiles in Arr

If you deleted 20+ profiles in Radarr/Sonarr at once, Clonarr would stack 20+ yellow toasts that needed their own scrollbar. Now you get one toast per Arr instance with the first few names and a "+N more" count.

### Improved — Unused Custom Formats scan

The scan used to silently hide custom formats that Radarr/Sonarr can include in filenames (the "Use in renaming" flag — typically streaming-service tags like AMZN, NF, language tags, version tags). That made the scan less useful exactly when you needed it — after deleting profiles and wanting to clean up the leftover CFs.

Now the scan shows everything, with three tabs in the result:

- **All unmanaged** — every CF not used by any sync rule
- **Rename-tagged only** — the subset Radarr/Sonarr can include in filenames (yellow badge)
- **Managed by Clonarr** — read-only list of CFs your sync rules use, with the Arr profile each one belongs to

If your file-naming format includes the `{Custom Formats}` token, a blue info box explains what deleting rename-tagged CFs does to future filenames (existing files on disk are not affected; re-syncing a profile from TRaSH or Profile Builder brings them back). If the token isn't in your format, a green box notes those CFs are safe to delete.

When rename-tagged CFs are present, you get two delete buttons: **Delete safe only** (keeps the rename-tagged ones) or **Delete all** (subtler outline). Both ask for confirmation before running.

## v2.2.4

A bundle of user-reported fixes and small UX improvements.

### Fixed — CF group toggle now respects each CF's "default" flag

When you toggled a TRaSH custom-format group on (e.g. `[Unwanted] Unwanted Formats`), Clonarr used to add every CF in the group to the profile. TRaSH marks some CFs in each group as the recommended defaults — that flag was being ignored. So a group with 15 CFs but 11 marked default added all 15 instead of just the 11.

Now only the marked-default CFs are auto-included. The other ones are still visible and one-click toggleable from the group; you choose which ones to add. Required CFs remain mandatory when the group is enabled. The same logic applies to user-created CF groups in CF Group Builder.

### New — Maintenance → "Unused Custom Formats" cleanup

A new cleanup action under Maintenance that finds custom formats on a Radarr/Sonarr instance which aren't used by any Clonarr sync rule and aren't tagged for use in filenames. You review the list and pick what to delete; the existing Keep List still protects names you want to hold onto.

Heads-up: the scan assumes Clonarr is the only thing managing CFs on the instance. CFs added directly in Radarr/Sonarr's UI, or via Recyclarr / Notifiarr / other tools, will show up as "unused" because Clonarr doesn't know about them.

Two safety checks prevent the worst-case outcome:

- The scan refuses to run if TRaSH guide data hasn't been pulled yet. Without it, every TRaSH-source CF in your sync rules looks unmanaged and you'd be shown "delete all your TRaSH CFs". You get a clear error pointing you to Settings → TRaSH Guides instead.
- If a TRaSH profile in a sync rule was renamed or removed upstream, the scan also checks the last sync history for that rule so previously-required CFs aren't mistakenly flagged.

### Fixed — Custom Format editor no longer wipes field values when you change Type

Typing a regex into a Release Title spec, clicking the Type dropdown by accident, and watching the regex disappear was painful. The editor now remembers field values per Type for the duration of the editing session — switch to another Type and back, your input returns. Compatible Types (like Release Title ↔ Release Group, which both have the same kind of "value" field) carry values forward without you doing anything. Genuinely-different Types still reset, since carrying a numeric value into a textbox doesn't make sense.

### Improved — sync result banner shows what changed

The summary banner after a sync used to read "Created: 0 CFs, Updated: 0 CFs, Scores: 0 updated" even when the sync had changed profile settings or the quality list — nothing in the summary indicated anything had happened. The banner now also shows Settings and Quality change counts, so language switches, min-score adjustments, quality-list edits, etc. are visible at a glance.

### Improved — language changes now show up in sync logs

When only the profile language changed during a sync, the log line said "profile settings changed" with no clue what triggered it (every numeric field would print as unchanged). Language is now included in the log line and in the sync history details panel.

### New — cross-Arr CF JSON import safety check

Importing a Radarr CF JSON into Sonarr (or vice-versa) used to silently misinterpret some specs. Example: a Source spec with value `7` means WEB-DL in Radarr but BlurayRaw in Sonarr — so a Radarr "WEB-DL" CF imported to Sonarr would silently start matching BlurayRaw releases instead.

The import now runs a compatibility check first and surfaces issues in a confirmation dialog:

- **Errors:** spec types that don't exist in the target app, or values that are out of range
- **Warnings:** specs whose canonical name resolves to something different in the target app (the Source value-7 case above falls here)

You can still click **Import anyway** if you know what you're doing — this is a safety check, not a hard block.

### Improved — group sort order is consistent everywhere

Profile Builder, Custom Formats list, Profile Detail, and Compare now all sort CF groups the same way: regular categories alphabetically, then the SQP groups, then "Other", then your own custom groups last.

## v2.2.3

Two small bug fixes from user reports.

### Fixed

- **Scoring Sandbox batch limit raised from 15 to 200 titles.** The previous cap blocked you from testing a profile against a full Prowlarr search worth of release-name variants — which is exactly what the sandbox is for. Clonarr still asks Radarr/Sonarr to parse one title at a time (no indexer hammering), and a "Parsing N titles, this may take a moment..." toast appears on batches over 30 so you know the wait is normal.
- **Custom Format JSON import now honors the "Use in renaming" flag.** Importing a TRaSH JSON like `pcok.json` (where the flag is set) silently landed it as false in the editor — you'd then have to remember to tick the box manually. Imports now bring that setting through correctly. The import dialog also notes that TRaSH-specific fields (`trash_id`, `trash_scores`) aren't imported — your imported CF lives as your own custom format, separate from TRaSH guide data.

## v2.2.2

UX patch — two fixes that protected against silent data loss, plus a few smaller UI improvements.

### Fixed

- **Custom-format filenames now keep the `!` prefix.** A common convention is to prefix your own CFs with `!` so they sort to the top in TRaSH-style listings. Clonarr was stripping the `!` when saving to disk, which meant `!FLUX` and `FLUX` collided on the same filename and one silently overwrote the other. Names with `!` now save under their own filename. Existing files migrate on next startup.
- **Toggling auto-sync on/off in the sync modal no longer wipes saved customisations.** If you opened the sync modal via "Save & Sync" on a fresh TRaSH profile and clicked the auto-sync toggle, the rule's saved CFs and score overrides got replaced with an empty state. The toggle now only flips the on/off flag — your saved customisations are only edited through Apply or the Edit pencil in the Sync Rules list.
- **"Showing X Custom Formats" counter** on the Custom Formats tab always rendered 0 due to reading the wrong field. Now shows the real total.

### Improved

- **Sync modal defaults to "Create new profile"** when opened from the profile list. It used to auto-flip to "Update existing profile" if there was matching sync history, putting you in overwrite mode without asking. The Edit pencil on a sync rule still goes straight to update — that's its purpose.
- **Confirmation dialog before overwriting an existing sync rule** via the explicit "Update existing profile" route. The dialog tells you exactly what will be replaced ("the saved rule with N CFs and M score overrides") and offers to cancel and use the Edit pencil instead.

## v2.2.1

Bug fix release. Addresses two filename-collision bugs in Clonarr's local storage that could silently overwrite saved profiles or custom formats.

### Fixed

- **Same-name profiles on Radarr and Sonarr no longer overwrite each other.** If you imported the same TRaSH profile to both apps, or built a custom profile with the same name on both via Profile Builder, saving the second one wrote over the first. Filenames now include an app-type suffix (`-radarr` / `-sonarr`) so each app gets its own file. Credit [@ColeSpringer](https://github.com/ColeSpringer) via [PR #28](https://github.com/prophetse7en/clonarr/pull/28).
- **Existing profile files now migrate to the new naming on startup.** PR #28's auto-rename was wired up for custom formats and CF groups but missed for profiles — without this, existing files kept their old names and only new saves used the suffix. Now everything migrates in one pass on first launch.
- **Collision protection during migration.** If two existing files would migrate to the same name (e.g. `HD` and `HD?` both clean to `hd-sonarr.json`), the alphabetically-first source wins; the rest keep their original names and you get a log warning telling you which one to rename. Before this guard, the second one silently overwrote the first during upgrade.

### What still might be unrelated

These fixes solve two specific collision cases. If you continue to see profile "reset to stock" symptoms, hex-named ghost CFs in your sync rules, or truncated sync history after upgrading, file a GitHub issue with details — those may be different root causes still under investigation.

### Recovery for already-affected installs

These fixes prevent future loss but don't recover data already overwritten. If you saw a profile reset or custom CFs disappear before upgrading:

1. **Re-import or rebuild** the affected profile and re-add personal CFs + score overrides manually. Going forward, each app gets its own file.
2. **Restore from a host-level backup** of `/config/profiles/` and `/config/custom/json/` from before v2.0.4 if you have one.

## v2.2.0

CF Group Builder redesign, a startup-pull fix, and a responsive top navigation bar from the community. What was going to ship as v2.1.2 grew enough that it became v2.2.0.

### Fixed

- **Pull interval "Disabled" now actually disables the startup pull.** Settings → TRaSH Guides → Pull interval set to Disabled was honored by the scheduled-pull loop but ignored at startup — so every container restart still did a fresh `git fetch`. Startup now respects the setting and loads the existing on-disk data without git ops if you have it set to Disabled. First-time launches still clone since Clonarr needs the data to work.
- **Status panel now correctly shows pull errors** when a pull fails on parsing or commit-hash lookup. Used to keep showing a clean state on top of a stale/corrupted snapshot.
- **Row layouts in CF Group Builder no longer collapse** in two places (Card A selected-highlight + the saved cf-groups list). Checkboxes used to wrap above CF names, and Edit/Delete buttons dropped to a third line on the only saved group.

### New

- **CF Group Builder — Selected CFs card.** A live preview at the top of the builder shows every CF currently in the group being built. Reorder via drag-and-drop in manual mode, set required / default per CF, or remove with the ×, all without scrolling back to the Custom Formats list. Works for new groups, local edits, and TRaSH copies.
- **CF Group Builder — hash lock toggle.** When editing or copying a group, a visible 🔒/🔓 toggle replaces the old save-time "keep vs regenerate" prompt. Locked (the default when editing) means typo fixes and minor rewording don't invalidate the group's identity — existing profile includes, prior exports, and synced Arr profiles stay valid. Unlocked means the identity changes as you type the name.
- **CF Group Builder — copy a TRaSH cf-group into the local builder.** A "TRaSH cf-groups" section above the builder lists every upstream group. Click Edit on any row to seed the form with its contents and save as your own local copy. The TRaSH repo is never written to.
- **Manual-order CF reorder via drag-and-drop.** Replaces the old ▲/▼ arrows. Same pattern as Scoring Sandbox and the Quality Structure editor.

### Changed

- **CF Group Builder is now three cards** — Selected CFs (live preview, where order lives), Custom Formats (browse + add), and Quality Profiles (include). Selected CFs in the Custom Formats list show with a blue background and green "IN GROUP" pill so you can see at a glance which ones you've already added.
- **Custom Formats list packs into 2+ columns on wide viewports** so short names like AMZN, 10bit, ATV don't waste a whole row each.
- **Responsive top navigation bar.** Tabs wrap on narrow viewports, the "TRaSH synced" label collapses gracefully, and the Changelog dropdown scales on mobile. Icon moved to `ui/static/icons/clonarr.png`. Credit [@ColeSpringer](https://github.com/ColeSpringer) via [PR #26](https://github.com/prophetse7en/clonarr/pull/26).

## v2.1.1

UX patch release. Profile Builder's "save without syncing" flow was always there — v2.1.0 just made it hard to discover and blocked for YAML-imported profiles. This release fixes both.

### Fixed

- **Imported profiles can now be opened in the Profile Builder for editing.** Previously, profiles created via YAML import (`Advanced → Import profile`) were rendered read-only — clicking the profile name sent you to a detail view with only "Save & Sync" / "Create New" buttons, and the Edit button was hidden. That made the "start a profile, come back to it later, finish it before pushing to Arr" workflow impossible for imported profiles. The backend always allowed edits; the frontend was gating on `source === 'custom'` in three places (`profile name click`, `Edit button`, `Edit button in detail view`). All three now accept any user-owned profile (`custom` / `import` / legacy empty source).
- **TRaSH-imported profiles now render their required CFs in the Builder.** Opening a TRaSH profile import (e.g. `base-profile.json` with 4 mandatory blocking CFs) in the Builder showed an empty Required CFs section — the CFs existed in `formatItems` with correct scores but weren't mirrored into `formatItemCFs`, which is what the Builder UI reads to render the Required section. The TRaSH convention is that every CF in `formatItems` is a mandatory CF of the profile; `parseTrashProfileJSON` now populates `FormatItemCFs` accordingly. Profiles imported before v2.1.1 get the same treatment via a frontend fallback in `openProfileBuilder` — no re-import needed.

### Changed

- **Profile Builder save-button labels clarified.** `Create Profile` → `Save Profile`, `Update Profile` → `Save Changes`. The existing Save-only action always saved locally without syncing to Arr (distinct from `Save & Sync` / `Create New` which push to an Arr instance), but the old labels didn't make that separation obvious when both options were visible side-by-side. Tooltips ("Save profile changes without syncing") unchanged.

### For existing users — how the save flow works

Profile Builder has two-tier saving:

1. **`Save Profile` / `Save Changes`** — saves locally in Clonarr only. Nothing touches Radarr/Sonarr. Perfect for drafts: start a profile, come back tomorrow, finish it, push it later.
2. **`Save & Sync`** or **`Create New`** — saves locally AND pushes to an existing or new Arr quality profile. Only shown when editing an existing profile.

This separation always existed — v2.1.1 just makes it more obvious and fixes the imported-profile gap.

## v2.1.0

### Added

- **CF Group Builder** — client-side generator for `cf-groups/*.json` files under Settings → CF Group Builder. Loads TRaSH's real cf-groups as starting points, filters by app type (Radarr/Sonarr), supports manual and alpha CF ordering, per-CF `required` / `default` toggles, category filter, multi-term search, scoped Select-all, bulk Mark-all / Clear-required / Clear-CFs / Clear-profiles, custom CFs with MD5 trash_id scoped by app-type, deduplication across cf-groups with accumulated group memberships, and export to downloadable JSON named with category prefix. Persists locally in browser storage. Profile cards reuse the Profiles-tab styling, collapsed by default, per-card select-all, reloads on appType switch. Makes it practical to ship custom exclusivity groups without editing JSON by hand.
- **Advanced Mode split into two toggles** — Settings now exposes "Show advanced Clonarr options" (existing) and a separate "Show TRaSH schema fields" toggle. Lets you see raw TRaSH fields (trash_id, includeCustomFormatWhenRenaming, etc.) without enabling the rest of Clonarr's advanced UI. Either, both, or neither — fully independent.

### Changed

- **Architecture refactor** — backend restructured from flat `ui/*.go` to standard Go layout: `internal/api/` (HTTP handlers split by domain — instances, cleanup, sync, autosync, trash, custom_cfs, custom_profiles, import, scoring, notifications, config, auth_handlers, routes, server, utils), `internal/core/` (models, config store, sync engine, TRaSH integration), `internal/arr/` (Radarr/Sonarr API clients), `internal/auth/` + `internal/netsec/` (security primitives unchanged), `internal/utils/` (`SafeGo`). `ui/` is now only the `//go:embed static` wrapper. Contributed by @ColeSpringer via revived PR #14. No user-facing behavior change — pure reorganization for maintainability.
- **Background panic recovery everywhere** — every goroutine wrapped via `utils.SafeGo`. One bad notifier/poller can no longer crash the whole process.
- **Golden Rule is now optional everywhere.** TRaSH renamed `[Required] Golden Rule` → `[Optional] Golden Rule` in PR #2711 upstream — both Golden Rule CFs (`Golden Rule UHD` and `Golden Rule HD`) are `required: false` in the schema and always were, but the group naming implied otherwise. Clonarr now treats the group as optional in the TRaSH-profile flow (profile detail, compare, builder) — picking zero is allowed, picking one is allowed, picking both is still forbidden (the exclusivity rule). Works with both the old and the renamed TRaSH repo name so existing installs don't break when TRaSH's PR merges upstream.
- **CF Group Builder for CF categorization** — formerly only TRaSH's own cf-groups drove the dropdown; now the UI surfaces the user's locally-built cf-groups alongside upstream ones and splits the "Ungrouped" bucket so it's obvious what hasn't been categorized yet.
- **Profile card sorting** — profiles within each card on the Profiles tab now alpha-sort, and cards themselves sort by their group integer (not a hardcoded name order) so new groups slot in correctly.
- **Sync history "Last Changed" time is frozen on apply.** Previously the column could drift as entries aged; now it's backfilled for existing entries at load and preserved via a frozen `AppliedAt` field going forward. Empty-state placeholder shown when entries exist but have no changes.

### Fixed

- **Stale git-lock files no longer permanently break the TRaSH pull.** A container kill during `git fetch --deepen=1` (or any other git op) can leave a `.lock` file behind. Next start failed with "fatal: Unable to create lock" until manual deletion. Reported by @fiservedpi in issue #23 with a one-line `shallow.lock` patch in PR #24. Broadened the fix to cover the full catalogue of locks that the same class of interrupt can leave behind: `HEAD.lock`, `index.lock`, `config.lock`, `packed-refs.lock`, `FETCH_HEAD.lock`, `shallow.lock`, and any `refs/**/*.lock`. Runs at the top of the existing-clone branch in `CloneOrPull`, before any git invocation. Safe — Clonarr is the only writer to `/data/trash-guides/.git` (single-process `pullMu` serializes all callers), so any lock found at startup is by definition stale from our own interrupted previous run. Credit @fiservedpi for the clean reproducer + patch that started the investigation.
- **C3 — config save no longer clobbers env-locked trust-boundary fields on no-change edits.** Unrelated setting saves could silently empty `TrustedNetworks` / `TrustedProxies` when the UI didn't touch them. Now guarded at every call site.
- **H3 — unauthenticated `/api/*` requests redirect to `/login`** instead of returning raw 401 JSON for browser-initiated navigation. API-key paths still return JSON 401. Centralized in the fetch wrapper so every handler inherits it.
- **H4 — `handleUpdateConfig` serialized to close a lost-update race.** Two parallel config edits could land in the wrong order; one lock per handler eliminates the interleave.
- **H5 — password-complexity UX on the setup wizard** gives progressive hints instead of a single rejection at submit. Matches Radarr/Sonarr feel.
- **Profile export omits the `language` field from Sonarr TRaSH JSON.** Sonarr schema doesn't include it at the profile level; previous exports added noise that round-tripped back as a dirty diff. Radarr exports unchanged (language is valid there).
- **Profile detail — cutoff override now syncs after an auto-correct.** If the chosen cutoff was invalid and the UI auto-corrected it, the override state stayed pointing at the old value until a manual change. Now auto-correct writes through.
- **Profile builder — auto-selected cutoff syncs to `pb.cutoff` immediately.** Same class of desync as above; the builder flow was independently affected.
- **Sync-history display** — backfills `AppliedAt` on load for entries that pre-date the field (so they don't all show the same placeholder time).
- **CF Group Builder** — scopes MD5 trash_id generation by app type (a Radarr CF and a Sonarr CF with identical names now get different trash_ids and don't collide when imported side-by-side). `cfgbDelete` guarded against overlapping clicks. Styled confirm modals instead of the browser-native `confirm()` dialog. Paste artefacts stripped from pasted descriptions.
- **Notification webhook validation** restored after refactor, with migration tests covering the v2.0.x-flat → v2.0.8-agents path.
- **UI polish** — readable placeholder text on dark inputs; renamed undefined `.config-input` class to the actual `.input` style.

### Notes for upgraders

Upgrading from v2.0.x is transparent — no config migration needed. If you have `cf-groups/*.json` files in `/config/custom-cfs/`, they're picked up automatically by the CF Group Builder dropdown alongside TRaSH's upstream groups. The v2.0.6 security baseline (authentication, trusted networks, API key) is unchanged.

Users who were manually deleting `.git/shallow.lock` after container restarts can stop — that's now handled automatically.

## v2.0.8

### Added

- **Notification Agents** — replaces the flat per-provider toggles under Auto-Sync → Notifications with an Instances-style list. Each notification channel (Discord, Gotify, Pushover) is now an independent agent with its own enable flag, credentials, severity routing, and optional `Name` field so you can run multiple agents of the same type (e.g. "Discord #main" + "Discord #trash" to separate sync alerts from TRaSH repo updates). Per-agent inline test button verifies credentials end-to-end. Migration auto-converts existing v2.0.x flat config on first startup — nothing to do manually. Contributed by @xFlawless11x via PR #15.

### Security

- Notification agent credentials masked in all `/api/config` responses (Discord webhooks, Gotify token, Pushover user key + app token). `preserveIfMasked` on update restores stored values when the UI round-trips the placeholder.
- `dispatchNotification` wraps `sendGotify` / `sendPushover` goroutines via `safeGo` — a panic in one notifier cannot kill the process.
- Inline notification-agent test endpoint hardened: `MaxBytesReader` 4096, unknown agent types return 400, `Cache-Control: no-store` on all responses.
- **T70 fix:** the session-persistence goroutine in `ui/auth/auth.go` is now wrapped in a panic-recovery helper. A theoretical panic inside `writeSessionsSnapshot` (e.g. an unexpected `os.WriteFile` error path) would previously have crashed the container. No known impact in production — defense in depth.

### CI

- `.github/workflows/ci.yml` gains `workflow_dispatch` trigger so the test matrix can be re-run manually from the Actions tab.
- `.github/workflows/docker.yml` now supports forks and self-hosted setups without Docker Hub credentials: Docker Hub login step is conditional on `DOCKERHUB_USERNAME` secret being set. `setup-qemu-action` pinned to v4.0.0. From PR #16.

## v2.0.7

### Fixed

- **Golden Rule (and other exclusive CF groups) can now be disabled at the group level.** Previously, groups that TRaSH marks with a "pick one" exclusivity hint in their description (like `[Required] Golden Rule UHD`) had their group-level toggle hidden in the profile detail / TRaSH-sync view — users had no way to say "I don't want this group at all", only "enable / disable each CF individually". That was inconsistent with how equivalent optional groups (HDR Formats, Optional Movie Versions, Audio Formats) behave, and stricter than what TRaSH's own schema supports (both Golden Rule CFs are `required: false`). The group toggle is now shown for every group including exclusive ones. Behavior:
  - Group ON + not exclusive → all non-required CFs auto-enabled (unchanged).
  - Group ON + exclusive → no CFs auto-enabled; user picks one via pick-one logic.
  - Group OFF → all CFs in the group cleared regardless.
  - The "only enable one" warning still shows when the group is expanded.

## v2.0.6

**⚠️ Breaking change:** Authentication is now enabled by default (Forms + "Disabled for Trusted Networks", matching the Radarr/Sonarr pattern). On first run after upgrade, Clonarr will redirect to `/setup` to create an admin username and password. Existing sessions are invalidated (cookie name changed from `constat_session` to `clonarr_session` as part of branding cleanup). Homepage widgets and external scripts hitting `/api/*` now need the API key (Settings → Security) — send as `X-Api-Key` header.

### Added

- **Authentication (Radarr/Sonarr pattern)** — `/config/auth.json` stores the bcrypt-hashed password + API key. Three modes:
  - `forms` (default): login page + session cookie, 30-day TTL.
  - `basic`: HTTP Basic behind a reverse proxy.
  - `none`: auth disabled (requires password-confirm to enable — catastrophic blast radius).
- **Authentication Required** — `enabled` (every request needs auth) or `disabled_for_local_addresses` (default — LAN bypasses).
- **Trusted Networks** — user-configurable CIDR list of what counts as "local". Empty = Radarr-parity defaults (10/8, 172.16/12, 192.168/16, link-local, IPv6 ULA, loopback). Narrow the list (`192.168.0.0/24`, `192.168.0.5/32`) for tighter control.
- **Trusted Proxies** — required when Clonarr sits behind a reverse proxy (SWAG, Authelia, etc.) so `X-Forwarded-For` is trusted.
- **Env-var override for trust-boundary config** — set `TRUSTED_NETWORKS` and/or `TRUSTED_PROXIES` in the Unraid template or `docker-compose.yml` to pin the values at host level. When set, the UI shows the field as locked and rejects edits — the trust boundary can only be changed by editing the template and restarting.
- **API key** — auto-generated on first setup, rotatable from the Security panel. Send as `X-Api-Key: <key>` header (preferred) or `?apikey=<key>` query param (legacy — leaks to access logs and browser history). For Homepage widgets, scripts, Uptime Kuma.
- **Change password** — from the Security panel. Requires current password. Invalidates all other sessions.
- **CSRF protection** — double-submit cookie pattern on all state-mutating requests. Transparent to browser users; scripts using the API key bypass (verified key required, not just presence).
- **Security headers** — `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`. Radarr-parity scope.
- **SSRF-safe notification client** — Discord and Pushover (both always external) now use a blocklisted HTTP client that refuses RFC1918/loopback/link-local/ULA/NAT64/CGN/doc-range targets with per-request IP revalidation (defeats DNS rebinding). Gotify stays on a plain client (LAN targets are legitimate for self-hosted Gotify).
- **Webhook and notification secret masking** — Discord webhook URLs, Gotify token, Pushover user key + app token, and Arr instance API keys are masked in API responses. Empty-on-unchanged-edit preserves the stored value on save (so editing unrelated fields doesn't clobber secrets).

### Fixed

- **T64 — live-reload no longer clobbers env-locked trust-boundary fields.** Previously any unrelated config save (session TTL, auth mode) could silently empty the env-derived trusted-networks slice. Now guarded at every call site.
- **T65 — `UpdateConfig` preserves all deployment-level fields.** Previously only `AuthFilePath` was preserved; `SessionsFilePath`, `MaxSessions`, and env-lock state could be silently dropped by a future caller building config from scratch. Defense-in-depth: also force-restores locked values from the internal state.
- **T66 — data races eliminated from `Middleware` / `TrustedProxies()` / `IsRequestFromTrustedProxy()`.** Config snapshot taken via `RLock` at the top; all downstream reads use the local value. Passes `go test -race`.

### Changed

- **Cookie rename** — `constat_csrf` → `clonarr_csrf`, `constat_session` → `clonarr_session`. Avoids browser-scope collision when both apps sit behind the same parent domain. Existing sessions won't survive the upgrade.
- **Basic realm** — `WWW-Authenticate: Basic realm="Clonarr"` (was `"Constat"` from initial port).
- **Setup page footer** — GitHub link points to `prophetse7en/clonarr` (was `/constat`).

### Security

- First-run forces the `/setup` wizard — no default credentials.
- bcrypt cost 12; password verify is timing-equalized (prevents user-enumeration via response timing).
- Session persistence via atomic write to `/config/sessions.json` (survives container restart).
- CIDR min-mask enforced (`/8` IPv4, `/16` IPv6) to reject mis-typed host bits masking as subnets.
- See `docs/security-implementation-baseline.md` in the repo for the full trap catalogue (T1–T66) behind the implementation.

### Notes for upgraders

- First boot redirects to `/setup`. Choose a strong password (≥10 chars, 2+ of upper/lower/digit/symbol).
- If you access Clonarr from the same LAN the host is on, the default "Disabled for Trusted Networks" mode will skip login for you — no change in day-to-day UX.
- Homepage / Uptime Kuma: use the API key from Security panel, send as `X-Api-Key` header.
- Lost your password: stop the container, delete `/config/auth.json` (credentials only — no profile data), restart. The setup wizard will run again.

## v2.0.5

### Fixed

- **Extra CFs showed hex IDs instead of names in Overridden Scores** — Score overrides on Extra CFs (CFs added to a profile but not part of the base TRaSH profile) displayed their trash ID (e.g. `82cc7396f79a`) instead of the CF name after Save & Sync. The display helpers only looked at CFs belonging to the base profile; they now fall back to the Extra CFs list so the correct name and default score are shown. Sort order in the panel also now uses real names. Same fix covers both TRaSH Extra CFs and user-created custom CFs added as extras.

## v2.0.4

### Fixed

- **Quality Definitions null values** — Sonarr/Radarr "Unlimited" (null) for preferred/max size showed as 0.0. Now uses `*float64` to distinguish null from explicit zero.
- **Sync All score oscillation** — Ring-buffer entries with different selectedCFs caused scores to flip-flop on every Sync All. Now deduplicates to latest entry per profile.
- **CF Editor dropdowns lost on edit** — Language, Resolution, and other select-type specs showed raw numeric values instead of dropdown. Three-part fix: schema matching, string coercion, and programmatic option population (replaces `<template x-for>` inside `<select>`).
- **Cutoff dropdown showing deleted group** — When quality structure override removed the TRaSH default cutoff group, dropdown showed the deleted name. Now auto-picks first allowed quality. Also fixed same `x-for`-in-`select` timing bug.
- **Language dropdown in Edit view** — Same programmatic population fix applied.
- **Custom CF filenames** — Regression from path traversal fix: files saved as `custom:hex.json` instead of readable names. Now uses sanitized CF name. Auto-migrates on startup.
- **GitHub #10** — Unknown quality names (group names without sub-items, cross-type names) now skipped with log warning instead of failing entire sync.
- **pprof debug endpoints removed** — `/debug/pprof/*` endpoints removed from release builds.

### Improved

- **Score Override UX** — Summary panel shows all overridden CFs when toggle is active, editable inline with per-CF ↻ reset button. Override count badge per CF group header.
- **Toggle labels** — "Override" → "Hide Overrides" when active (General, Quality, CF Scores, Extra CFs).
- **Extra CFs layout** — Fixed-width columns (toggle | name 180px | score 65px), sorted A→Z.
- **Keep List redesign** — Side-by-side layout: search + Add/Add all on left, 3-column CF list on right. Batch "Add all (N)" matching, "Remove all" button.
- **Sync Rules default sort** — A→Z by Arr Profile name instead of ring-buffer insertion order.
- **Per-webhook Discord test** — Sync and Updates webhooks each have independent Test buttons.

## v2.0.3

### Added

- **Docker Hub mirror** — Image now published to both GHCR (`ghcr.io/prophetse7en/clonarr`) and Docker Hub (`prophetse7en/clonarr`). Use Docker Hub if your platform can't pull from GHCR (e.g. Synology DSM with older Docker).
- **Per-webhook Discord test buttons** — Sync webhook and Updates webhook each have their own Test button.

## v2.0.2

### Added

- **Pushover notifications** — Third notification provider alongside Discord and Gotify. Collapsible provider sections with status indicators and test buttons. Discord can now be toggled on/off. (Community contribution by @xFlawless11x, PR #12)

### Fixed

- **GHCR pull fails on older Docker clients (Synology, DSM)** — Multi-arch builds produced OCI image indexes that older Docker versions can't parse. Added `provenance: false` to CI workflow to force Docker manifest list v2 format.

## v2.0.1

### Fixed

- **Dry-run Apply button shows wrong instance** — When selecting a non-default instance in the sync modal's Target Instance dropdown, the dry-run results banner showed "Apply to [default instance]" instead of the selected instance. Now uses `syncPlan.instanceName` from the backend.

## v2.0.0

### Compare — Redesigned

- **Table layout** for Required CFs and CF Groups — current vs TRaSH values side-by-side with checkboxes per row
- **Profile Settings table** — compares Language, Upgrade Allowed, Min/Cutoff/Upgrade scores against TRaSH defaults
- **Filter chips** — All / Only diffs / Wrong score / Missing / Extra / Matching to focus on what matters
- **Golden Rule picker** — auto-selects HD or UHD variant based on what's in use, with cascade logic (inUse → default+required → default → first)
- **Per-card Sync selected** — sync changes per section (Required CFs, each CF Group, Settings) instead of all-or-nothing
- **Toggle all** link per card header for quick select/deselect
- **Score override badges** — blue "OR" badge when a score difference is intentional (from your sync rule overrides)
- **Score-0 extras via sync history** — CFs added via "Add Extra CFs" with score=0 now correctly appear in Compare instead of being silently dropped
- **Exclusive group radio behavior** — "pick one" groups work correctly with proper counting

### Sync History & Rollback — New

- **History tab** between TRaSH Sync and Compare — dedicated change log for all synced profiles
- **Ring-buffer storage** — last 10 change events per profile (no-change syncs only update the timestamp)
- **CF set-diff tracking** — catches all CF changes including score-0 CFs from group enable/disable
- **Detailed change log** — CFs added/removed, scores before→after, quality items toggled, settings changed
- **Sortable columns** — TRaSH Profile, Arr Profile, Last Changed, Events
- **Rollback** — restore a profile to any previous state with one click. Confirmation shows what will be reversed. Auto-disables auto-sync to prevent overwrite
- **Auto-refresh** — History tab updates in real-time after sync operations

### Profile Detail — Redesigned

- **General + Quality cards** with blue/purple stripe design and per-section override toggles
- **Inline Quality Items editor** — expands inside the Quality card (same as Builder) with drag-and-drop grouping
- **Quality card spans full width** when editor is open (prevents CSS column overflow)
- **Override summary bar** — shows active overrides with per-section and "Reset all" controls

### Profile Builder — Redesigned

- **Init card with tabs** — TRaSH template / Instance profile (replaces cluttered "Start from" row)
- **General + Quality cards** matching the Edit view's visual language
- **Golden Rule + Miscellaneous variants** as sub-section inside Quality card
- **Collapsible Advanced Mode** behind devMode flag
- **Shared Quality Items editor** — Builder and Edit view share the same drag-drop editor code (parameterized with target='edit'|'builder')
- **Import from instance improved** — consults sync history for score-0 extras, resolves custom CFs, surfaces all CFs in Required CFs section
- **Button label** — "Editing Items" → "Done" (describes action, not state)

### Settings — Redesigned

- **Sidebar + content panel** layout matching vpn-gateway and PurgeBot
- Six sections: Instances, TRaSH Guides, Prowlarr, Notifications, Display, Advanced
- **Prowlarr gets its own section** (split from Advanced) with custom search categories per app type
- Green left-border active indicator, centered layout (1100px max-width)

### Scoring Sandbox — Improved

- **Custom Prowlarr search categories** — configurable Radarr/Sonarr category IDs for indexers that don't cascade root IDs
- **Numeric release group fallback** — trailing numeric groups like `-126811` now parsed correctly when Arr returns empty
- **Per-row selection + filter** — checkbox per row, "Filter to selected" toggle, "Reset filter"
- **Drag reorder** — manual sorting with drag handles (disabled during filter to prevent confusion)
- **Copy-box modal** — shareable plain-text summary per release (title, parsed metadata, matched CFs, scores)
- **Language CFs stripped** — "Wrong Language" and "Language: *" CFs excluded from scoring (Parse API can't evaluate without TMDB context)
- **Stable drag keys** — `_sid` identity tracking prevents DOM glitches during reorder

### Browser Navigation — New

- **Back/forward works** — `pushState` on every section/tab change, `popstate` listener restores state
- **URL hash routing** — e.g. `#radarr/profiles/compare`, `#settings/prowlarr`, `#sonarr/advanced/scoring`
- **Hash validation** — invalid hashes fall back to defaults (no blank page)
- **Initial entry seeded** — `replaceState` ensures the first Back click has somewhere to go

### Other Improvements

- **Sonarr language** — language field hidden everywhere for Sonarr (removed in Sonarr v4, not in TRaSH Sonarr profiles)
- **Sortable Sync Rules columns** — TRaSH Profile and Arr Profile headers clickable to sort A→Z / Z→A
- **Sync Rules renamed** from "Sync Rules & History" (History has its own tab now)

### Fixed

- **GitHub #10** — "WEB 2160p not found in definitions" when syncing. Quality names not in definitions are now skipped with a log warning instead of failing the entire sync
- **XSS sanitization** — all `x-html` bindings now wrapped in `sanitizeHTML()` (3 were missing)
- **Path traversal** in custom CF create endpoint
- **Shared quality editor state leak** — `qualityStructureEditMode` no longer leaks between Builder and Edit view
- **`pb.qualityItems` identity tracking** — `$watch` auto-assigns stable `_id` on every reassignment
- **Sonarr Language "Unknown" diff** — no longer shows false Language diff in Compare for Sonarr profiles
- **`alert()` → toast** — all browser alerts replaced with toast notifications

### Security

- All `x-html` bindings sanitized via `sanitizeHTML()`
- `GetLatestSyncEntry` returns defensive copy (not pointer into config slice)
- Path traversal prevention in custom CF file operations
- API key masking on all config responses

## v1.9.0

### Added

- **Clone profile** — Clone button on sync history row creates a copy of a synced profile with a new name, including all overrides, quality structure, and behavior settings.
- **Inline rename** — Click the Arr profile name in sync history to rename it directly. Changes are applied to the Arr instance and local sync history. Duplicate name detection prevents accidental overwrites.
- **Dry-run settings/quality preview** — Dry-run now shows settings changes (min score, cutoff, language, upgrade until) and quality item changes (enabled/disabled) — same detail level as the apply result.
- **Arr profile name in Edit header** — When editing a synced profile, the header shows which Arr profile it syncs to (e.g. "Sonarr → WEB-2160p").

### Fixed

- **"Delete CFs & Scores" cleanup now respects Keep List** — Score reset previously zeroed ALL scores across every profile, even for CFs in the Keep List. Now only scores for the actually deleted CFs are reset.
- **Safer cleanup order** — "Delete CFs & Scores" now deletes CFs first, then resets scores. If CF deletion fails partway through, orphaned scores are harmless. Previously scores were zeroed first, which was unrecoverable if CF deletion then failed.
- **Button text invisible in several modals** — Pull, Preview, Apply, Download Backup, and Create/Update Profile buttons appeared as empty green/colored rectangles. Caused by `<template x-if>` inside `<button>`, which browsers handle inconsistently. Replaced with `<span x-show>` across 9 buttons.
- **Cleanup descriptions clarified** — "Delete All CFs" and "Delete All CFs & Scores" descriptions now state "(respects Keep List)" so the relationship with the Keep List above is clear.
- **Auto-sync checkbox in sync modal** — "Auto-sync this profile" checkbox couldn't be unticked after Save & Sync. The binding checked if a rule *existed* rather than if it was *enabled*.
- **Auto-sync rule not updated on profile change** — Changing target Arr profile in sync modal dropdown didn't update the auto-sync rule reference, causing stale checkbox state.
- **CF score overrides lost after Done** — Static score display always showed TRaSH default after closing the override panel. Now shows overridden values in yellow.
- **Alpine errors on quality structure** — `item.items.length` crashed on non-group items (undefined), cascading into reactive state corruption that affected CF score overrides.
- **Custom CF false "update" on every sync** — Custom CFs with numeric field values (e.g. resolution "2160") were always reported as changed because the stored string didn't match Arr's integer. Values are now normalized before comparison.
- **Profile Builder label clarity** — "Create New Profile" → "New Profile", "Import" → "Import JSON", builder "Import" row → "Start from" to distinguish file import from Arr instance import.
- **Extra CFs score-0 visibility** — CFs with score 0 stayed visible in "Other" after being added to extras because `!0` is `true` in JavaScript. Fixed with explicit `undefined` check.

### Improved

- **Extra CFs Added list** — Multi-column layout (2 cols >10, 3 cols >20) matching the Other list, preventing long single-column scrolling.

### Changed

- **Icon buttons** — Sync history action buttons (Edit, Sync, Clone, Remove) replaced with compact icons + tooltips for a cleaner layout.

## v1.8.8

### Fixed

- **Custom CF storage — eliminate cross-app name collisions** — Imported custom formats with identical names in Radarr and Sonarr (e.g. `!LQ`) no longer get a `(2)` suffix. CFs are now stored in app-scoped directories (`/config/custom/json/{radarr,sonarr}/cf/`). Existing installations migrate automatically on startup — old files are moved to the correct subdirectory and collision suffixes are stripped.
- **CF editor Type dropdown empty on first open** — The "Type" dropdown in the Custom Format editor showed "Select type..." instead of the actual type (e.g. Source, Release Group) when opening a CF for the first time. Root cause: `<template x-for>` inside `<select>` is invalid HTML and the browser silently removes it. Replaced with programmatic option creation via `x-effect`.
- **Export TRaSH JSON broken over HTTP** — The "Export TRaSH JSON" button in the CF editor silently failed on non-HTTPS connections (e.g. LAN access). Replaced with a proper export modal showing formatted JSON with a Copy button, matching the profile builder export style.

## v1.8.7

### Fixed

- **Custom Format editor — context dropdown showed wrong app types** — When editing a user-created CF, the "Trash Scores → Context" dropdown listed all contexts regardless of app type. A Sonarr CF's dropdown showed Radarr-only SQP tiers (`sqp-1-1080p`, `sqp-2`, etc.) and `anime-radarr`. The list is now derived dynamically from the actual TRaSH-Guides CF JSONs on disk via a new `/api/trash/{app}/score-contexts` endpoint, so Sonarr CFs only show Sonarr contexts (including `anime-sonarr`) and Radarr CFs only show Radarr contexts (with all SQP tiers). New contexts added by TRaSH upstream are picked up automatically without code changes.

### Improved

- **Sync Profile modal — clearer dropdown labels and descriptions** — All three dropdowns (Add / Scores / Reset) had labels and descriptions that either implied the wrong behavior or hid important details. Rewritten against the actual `BuildSyncPlan` / `ExecuteSyncPlan` logic so each option states exactly what it does:
  - **Scores:** "Enforce TRaSH scores" / "Allow custom scores" suggested TRaSH defaults override everything and that "custom scores" meant Clonarr-side overrides. Both misleading — Clonarr score overrides apply in *both* modes, and the real distinction is how Clonarr handles manual edits made directly in Arr's UI. Renamed to "Overwrite all scores in Arr" / "Preserve manual edits in Arr" with descriptions that spell out the behavior precisely.
  - **Add:** "Automatically add new formats" didn't mention that this mode respects manual CF removals in Arr (the actual reason to pick it over "add missing"). Renamed to "Respect manual removals — only add new ones" and the description now explains the `lastSyncedSet` comparison and the first-sync edge case.
  - **Reset:** "Reset unsynced scores to 0" didn't clarify that only non-zero scores are touched, or what "unsynced" means. Renamed to "Zero out orphaned scores" and the description spells out that it targets CFs in the target Arr profile that are no longer part of this sync.
  No logic change — pure text and label rewrite.
- **File Naming tab — verbatim TRaSH-Guides text** — All descriptions on the File Naming tab now quote TRaSH-Guides directly instead of paraphrasing. Clonarr is a TRaSH sync tool; it should use the wording the guide maintainers have crafted. Replaced the "Why use a naming scheme?" and "IMDb vs TVDb / TMDb" info cards, per-scheme descriptions (Original Title, P2P/Scene), section descriptions for Movie File/Folder Format, Episode/Series/Season Folder Format, and the Plex "Edition Tags" warning with their TRaSH-Guides source text. Source file paths documented in the UI markup.

## v1.8.6

### Added

- **Quality Group editor in TRaSH sync overrides** — Edit quality groups directly from the Customize Overrides dialog without opening Profile Builder. Drag-and-drop to reorder, drop on a row to merge, click a group name to rename. Create / rename / merge / ungroup / delete / reorder groups inline.
- **Multi-arch GHCR builds** — `linux/amd64` + `linux/arm64` (Apple Silicon support).

### Fixed

- **Memory leak** — Every API call created a new `http.Client` with its own connection pool, accumulating ~2-3 MiB/hour of unreclaimable transport state. Replaced with two shared clients (one for Arr/Prowlarr API, one for notifications). Also fixed event slice reslicing to release old backing arrays.
- **Five sync diff blindspots** — Sync previously missed Radarr-side changes that kept the same set of allowed qualities: reorder items, reorder groups, extracting a quality from a group, cutoff change, and upgradeUntil change. The diff was set-based and silently ignored ordering and structure. Replaced with a structure-aware fingerprint that captures ordering, group structure, and allowed-state. Covers Auto-Sync, manual Sync, and Sync All.
- **Sync result banner hiding change details** — After Save & Sync, the profile detail banner only showed `cfsCreated` / `cfsUpdated` / `scoresUpdated` counts. Quality flips, cutoff changes, and per-CF changes were in the backend response but never rendered. Banner now lists the full details.
- **Imported profile toast hiding change details** — Same blindspot in the `startApply` toast path. Now renders the full details list like `Sync` / `Sync All` already did.
- **Quality structure override loss on auto-sync** — Enabled structure overrides now survive every sync regardless of upstream TRaSH quality/CF/score changes.
- **Cutoff handling with structure override** — Cutoff dropdown reads from the override structure when set (so renamed/created groups appear). "Reset to TRaSH" properly clears the structure override.

## v1.8.5

### Fixed

- **Zombie process leak** — `git auto-gc` was detaching as an orphan subprocess and getting reparented to the Go binary running as PID 1, which the Go runtime does not reap. Accumulated ~79 zombies in 6 hours under normal load. Fix: `tini` as PID 1 in the Dockerfile (`ENTRYPOINT ["/sbin/tini", "--", "/entrypoint.sh"]`), plus `git config gc.auto=0` on the TRaSH data dir in `ui/trash.go` (both the fresh-clone and migration code paths). Verified zero zombies after 3+ hours in production.

## v1.8.4

### Fixed

- **CF tooltip showing raw markdown** — Descriptions with Wikipedia links (e.g. streaming service CFs) now display as clean text instead of raw markdown syntax

## v1.8.3

### Fixed

- **Browser autofill popup on Settings** — URL and token fields no longer trigger browser password save/fill dialogs

## v1.8.2

### Improved

- **Sync Rules column headers** — TRaSH Profile, Arr Profile, Auto-Sync, Details, and Actions columns with consistent alignment across all rows
- **Arr Profile ID** — Profile ID shown next to Arr profile name (e.g. `ID 23`) for easy identification
- **Builder Synced Profiles** — Same column layout as TRaSH sync (Your Profile, Arr Profile, Details, Actions)
- **Text readability** — All secondary text lightened from `#484f58` to `#6e7681` across all tabs (quality sizes, scoring sandbox, settings, compare, builder)
- **Healthcheck suggestion UI** — Suggestion box hidden when no Extra Parameters command is available (e.g. distroless images)

### Fixed

- **conflicts.json parser** — Updated to match the TRaSH Guides PR #2681 schema where trash_ids are object keys, not fields. Ready for when the PR merges.

## v1.8.1

First stable release — all previous beta versions consolidated.

### Features
- **Gotify push notifications** — Configurable Gotify support for all notification types (auto-sync, cleanup, repo updates, changelog). Per-level priority toggles (Critical/Warning/Info) with customizable priority values.
- **Second Discord webhook** — Separate webhook for TRaSH Guides updates (repo changes, weekly changelog), keeping sync notifications on the main webhook.
- **Settings reorganized** — Collapsible accordion sections: Instances, Notifications, Auto-Sync, Advanced. Cleaner layout as settings grew.

### Bug fixes
- **Gotify fires independently of Discord** — Notifications no longer require a Discord webhook to be set. Gotify and Discord send independently.
- **Priority value 0 preserved** — Gotify priority value of 0 (silent) now persists correctly through restarts instead of being reset to defaults.

## v1.8.0-beta

### Features
- **Auto-sync GUI toasts** — When scheduled or manual pull triggers auto-sync, toast notifications show detailed results (CF names, score changes, quality items) with staggered 3s delay between multiple profiles.
- **Detailed sync toasts** — quickSync, Sync All, and toggle auto-sync now show specific changes (e.g. "Repack/Proper: 5 → 6") instead of just counts.
- **Sync All respects auto-sync** — Only syncs profiles with auto-sync enabled. Shows warning if no profiles qualify.
- **Scheduled pull diff toast** — Scheduled pulls show "TRaSH updated: ..." toast in GUI automatically.
- **Instance version display** — Settings shows "Connected · vX.Y.Z" for Radarr, Sonarr, and Prowlarr consistently.
- **Prowlarr auto-test** — Prowlarr tested on init and every 60s alongside Radarr/Sonarr.

### UI improvements
- **Sync rules layout** — Fixed min-widths for profile names, arrow, Arr name, and auto-sync toggle for vertical alignment across all rules.
- **Larger arrow** — Profile → Arr arrow more visible (15px, lighter color, centered margins).
- **Settings layout** — Instance URL inline after name, version on same line as Connected.

## v1.7.9-beta

### Features
- **Compare overhaul** — Compare tab now shows profile settings (min score, cutoff, language, upgrade allowed, quality items) alongside CF comparison. All sections in collapsible cards with summary badges and status icons.
- **Settings sync from Compare** — Checkboxes on each setting/quality diff: checked syncs to TRaSH value, unchecked keeps current value as override. Overrides passed to sync modal automatically.
- **Override and custom CF badges on sync rules** — TRaSH Sync tab shows separate pills: blue "X custom CFs" for user-created formats, amber "X overrides" for score/quality/settings overrides. Tooltips explain each.
- **Auto-sync immediate run** — Enabling auto-sync toggle now runs sync immediately instead of waiting for next TRaSH pull.
- **Pull toast notification** — Manual pull shows toast with result: "TRaSH data up to date" or diff summary.
- **conflicts.json support** — Auto-deselect conflicting CFs when TRaSH merges conflicts.json. Activates automatically on pull.

### Bug fixes
- **Optional exclusive groups (SDR)** — Can now deselect all toggles. Golden Rule still requires at least one active.
- **Sync All Fixes** — Confirm dialog with profile names. Correct profile pre-selection via resyncTargetArrProfileId.
- **Required CFs counts** — Compare badges now show section-specific counts (not global totals that included grouped CFs).
- **Auto-sync hidden in Compare sync** — Sync modal from Compare hides auto-sync toggle.
- **Select option type mismatch** — Fixed String vs number comparison for Arr profile dropdown pre-selection.
- **Shallow clone diff detection** — Pull diff works reliably with shallow clones (fetch uses `--deepen=1`).

### Internal
- Prepared conflicts.json parsing (ConflictsData structs, API endpoint, frontend loading). Zero-downtime activation when TRaSH merges PR #2681.

## v1.7.7-beta

### Bug fixes
- **Profile Builder buttons missing** — `_resyncReturnSubTab` and `_resyncNavigating` were not declared in Alpine data, causing console errors and hiding Create/Save/Sync buttons entirely.
- **Top action bar in Profile Builder** — Save/Sync buttons now shown at top of builder (not just in sticky bottom bar), matching user expectation.
- **Auto-sync hidden for builder profiles** — Sync modal no longer shows auto-sync toggle for builder profiles (manual sync only, prevents TRaSH/builder conflicts).

## v1.7.6-beta

### Features
- **Git diff Discord notifications** — "TRaSH Guides Updated" now shows actual file changes (Added/Updated/Removed per CF, profile, group) via git diff instead of stale updates.txt entries.
- **Separate weekly changelog notification** — "TRaSH Weekly Changelog" Discord notification sent only when TRaSH updates their changelog (amber embed, distinct from per-pull blue notifications).
- **Latest Update in GUI dropdown** — Changelog dropdown now shows last pull's actual changes at the top, with timestamp and commit range. TRaSH Changelog (updates.txt) shown below.
- **Next pull countdown** — Header bar shows time until next scheduled pull (auto-updates every 30s).
- **Arr profile name in Discord** — Auto-sync Discord notifications show Arr profile name when different from TRaSH profile name.
- **CF tab uses TRaSH groups** — Custom Formats tab now uses actual TRaSH CF group files as categories instead of hardcoded fake categorization. Each group file is its own collapsible section with color-coded borders.
- **Multi-column CF lists** — CF lists with 10+ items use 2 columns, 30+ use 3 columns for compact display.

### Bug fixes
- **CF description duplicate name** — TRaSH markdown descriptions started with a bold title line repeating the CF name. Now stripped automatically.
- **Pull remote URL sync** — Changing repo URL in settings now updates the git remote before fetching. Previously the old remote was used until re-clone.
- **Quality override flip-flop** — Quality overrides (user-toggled resolutions) are now applied before comparing with Arr state, preventing false Enabled/Disabled changes on every sync.
- **Discord "no changes" spam** — Auto-sync no longer sends Discord notifications for profiles that are already in sync.
- **Discord bullet point formatting** — Fixed indented bullet points rendering incorrectly in Discord embeds.
- **Manual pull sends Discord notification** — Manual pull button now triggers "TRaSH Guides Updated" notification (previously only scheduled pulls did).
- **timeAgo auto-updates** — Sync timestamps in UI now update automatically every 30s without manual refresh.
- **Sync history auto-reload** — Frontend detects when scheduled pull completes and reloads sync data automatically.
- **Last diff persisted to disk** — Latest Update diff survives container restarts.
- **Unique category colors** — Fixed duplicate colors for Streaming Services, Optional, Resolution, and HQ Release Groups categories.
- **Improved text contrast** — Fixed dark-on-dark text for commit hash, changelog counts, and PR links in UI.
- **Dockerfile version** — Updated from 1.7.2-beta to 1.7.6-beta.

## v1.7.5-beta

### Bug fixes
- **Builder/TRaSH sync rule separation** — Auto-sync disabled for builder profiles (manual sync only). Prevents builder rules from overwriting TRaSH sync history on pull.
- **Auto-sync rule updated on source change** — Syncing a TRaSH profile to an Arr profile with a builder rule now converts the rule permanently. No merge-back possible.
- **Confirm dialog on source change** — Warning shown when syncing overwrites a rule of different type (Builder→TRaSH or TRaSH→Builder).
- **Startup cleanup safety** — Cleanup skips instances returning 0 profiles (race condition when Arr is still starting).
- **Reset Non-Synced Scores** — Now includes extra CFs, custom CFs, and all CFs from sync history. Previously only checked standard TRaSH profile CFs, causing user-synced CFs to be falsely flagged.

## v1.7.4-beta

### Features
- **Instance health check every 60s** — Connection status now updates automatically within a minute when instances go up or down (was 5 minutes).
- **Comprehensive debug logging** — Cleanup, auto-sync, TRaSH pull, and sync errors now all logged to debug.log for easier troubleshooting.
- **Profile Builder description** — Clarified as "For advanced users" with amber warning, pointing users to TRaSH Sync tab.

### Bug fixes
- **Sync errors shown as "no changes"** — Backend returns `{"error":"..."}` but frontend only checked `result.errors` (array). Connection failures now correctly show red error toast.
- **Error badge persists through toggle** — Toggling auto-sync no longer clears the error badge. Error clears only when a sync succeeds.
- **Sync All/quickSync sets error badge** — Manual sync failures now set lastSyncError on auto-sync rules, not just auto-sync failures.
- **Sync All toast type** — All failures = red, some = amber, none = blue (was always amber or blue).

## v1.7.3-beta

### Features
- **Builder sync rules in Builder tab** — Builder synced profiles now shown in Profile Builder tab instead of TRaSH Sync, with distinct tooltips and "Sync All" per tab.
- **Discord notifications for settings changes** — Auto-sync notifications now show profile settings changes (Min Score, Cutoff Score, etc.) and zeroed scores with CF names.

### Bug fixes
- **Create-mode cutoff override preserved** — Cutoff override no longer replaced by first allowed quality when user's chosen cutoff is still valid.
- **Update-mode settings-only changes detected** — HasChanges() now always executes for updates, catching min score and cutoff changes that were previously skipped.
- **Cutoff read-only display shows override** — After Done, cutoff override now shown in amber instead of always showing TRaSH default.

## v1.7.2-beta

### Features
- **Add Extra CFs** — Add any TRaSH CF to a profile via Customize overrides. CFs organized in real TRaSH groups with collapsible headers, toggles, and search. Default scores from profile's score set.
- **Quality overrides redesign** — Dynamic columns, toggle switches, amber override indicator.
- **UI polish** — Column layout for Profile section, toggle switches for override panel, number input spinners removed globally.

### Bug fixes
- **quickSync fallback for importedProfileId** — Pre-v1.7.1 sync history entries now check auto-sync rule as fallback, preventing builder profiles from zeroing on upgrade.
- **Extra CFs persisted** — Restored on resync, included in auto-sync rules and quickSync.
- **Extra CF browser wrong type** — Reset on profile switch to prevent showing radarr CFs for sonarr.
- **Resync loads grouped browser** — extraCFGroups populated after resync (was empty).
- **Reset to TRaSH clears Extra CFs** — Toggle, search, and selections all cleared.
- **CF name casing auto-corrected** — CFs with wrong casing (e.g. HULU vs Hulu) are now updated to match TRaSH's canonical name on sync.
- **Orphaned scores case-insensitive** — Maintenance Reset Non-Synced Scores no longer flags CFs with different casing as out of sync.
- **Tooltip links clickable** — SQP description tooltips now have styled, clickable links. Tooltip stays visible when hovering over it.
- **CF info icon more readable** — Info icon and trash ID in builder now use lighter color for better visibility.

## v1.7.1-beta

### Features
- **Per-CF score overrides on ALL CFs** — Score overrides now work on required CFs and core formatItems, not just optional. Enables overriding scores on CFs like Anime Dual Audio while keeping everything else synced with TRaSH.
- **Create New button** — Duplicate a synced profile as a new Arr profile with different settings. Available on both TRaSH and builder profiles.
- **Builder badge in Sync Rules** — Blue "Builder" tag identifies profiles from Profile Builder.
- **Info banner for builder edits** — Warning when editing builder profiles from Sync Rules that changes affect the profile itself.
- **Sync behavior in create mode** — Add/Scores dropdowns with dynamic descriptions.
- **Edit/Sync/Sync All** — Sync Rules buttons for quick actions with toast result summaries.
- **Custom CF amber grouping** — Custom CFs in dedicated amber-styled category.
- **Toast notifications** — Centered, progress bar, multiline for Sync All breakdown.
- **Profile group sorting** — Standard → Anime → French → German → SQP.

### Bug fixes
- **Builder profile resync zeroed scores** — Resync/quickSync from TRaSH Sync tab fell back to TRaSH base profile instead of imported profile. Now correctly sends importedProfileId.
- **Edit from Sync Rules opened wrong view** — Builder profiles now open in builder editor with correct values.
- **Dry-run/apply reset to TRaSH profile** — After dry-run on imported profiles, code opened TRaSH base profile detail, losing all builder settings.
- **Instance data survives delete+recreate** — Orphan migration now checks instance type to prevent cross-type contamination.
- **Multi-instance support** — Builder sync functions find correct instance from sync history instead of assuming first.
- **API key field appeared empty** — Edit mode shows "Leave empty to keep current key".
- **Stale _resyncReturnSubTab** — Cleared on manual tab switch to prevent stale navigation state.
- **History matching for imported profiles** — Also checks importedProfileId for profiles without trashProfileId.
- **Prowlarr test connection** — Fixed "authentication failed (HTTP 401)" when testing Prowlarr after page refresh.

### Refactoring
- **Generic FileStore[T]** — profileStore 239→14 lines, customCFStore 248→76 lines.
- **Handler helpers** — decodeJSON/requireInstance reduce boilerplate across 10+ handlers.
- **22 unit tests** — sync behavior, field conversion, score resolution, FileStore.

## v1.7.0-beta

### Features
- **Per-CF score overrides** — Override individual CF scores in sync mode. Enable "CF scores" in Customize overrides to edit scores on optional CFs. Overrides persist through auto-sync and resync.
- **Edit/Sync/Sync All buttons** — Sync Rules now has Edit (open profile), Sync (one-click resync), and Sync All (resync all profiles on instance) with toast result summary.
- **Custom CF amber grouping** — Custom CFs displayed in a dedicated amber-styled "Custom" category in CF browser.
- **Sync behavior in create mode** — Add and Scores dropdowns now visible when creating new profiles. Dynamic descriptions explain each option.
- **Profile group sorting** — Standard → Anime → French → German → SQP. New TRaSH groups appear before SQP.
- **Toast notifications** — Centered top, progress bar, auto-dismiss. Used for sync results, cleanup events, and errors.
- **Auto-sync rule on every sync** — Syncing a profile always creates an auto-sync rule (disabled by default). Toggle on/off directly from Sync Rules.
- **Multiple profiles from same TRaSH source** — Same TRaSH profile synced to multiple Arr profiles with different overrides and CF selections.
- **Discord cleanup notifications** — Amber embed when synced profiles are auto-removed because the Arr profile was deleted.
- **Friendly connection errors** — User-friendly messages instead of raw TCP errors in Discord and Settings.
- **Instance data survives delete+recreate** — Sync history and rules preserved when instance is removed and re-added.

### Refactoring
- **Generic FileStore[T]** — Replaced duplicated CRUD in profileStore (239→14 lines) and customCFStore (248→76 lines).
- **Handler helpers** — `decodeJSON` and `requireInstance` reduce boilerplate across 10+ handlers.
- **22 unit tests** — Coverage for sync behavior, field conversion, score resolution, and FileStore operations.

### Bug fixes
- **Cutoff error on resync** — Cutoff resolved against stale quality items. Now resolved after rebuild.
- **Min Score / overrides not syncing** — Overrides not applied in create mode, not saved in auto-sync rules, not sent when only profile settings changed.
- **Resync didn't restore settings** — Optional CFs, overrides, behavior, target profile, and score overrides now fully restored.
- **SnapshotAppData missing Naming deep-copy** — Shared pointer could cause data corruption on concurrent access.
- **Custom CF field format** — TRaSH `{"value":X}` now converted to Arr array format on write, preventing HTTP 400 errors.
- **Deleted auto-sync rule still running** — Race condition fix with fresh config re-check before execution.
- **Same TRaSH profile overwrote sync history** — Rekeyed from trashProfileId to arrProfileId throughout.
- **Stale sync history after profile deletion** — Auto-cleaned on pull, page load, with Discord notification.
- **Create mode contaminated existing profile** — syncForm.arrProfileId now reset when switching to create mode.
- **Keep List search, File Naming feedback, confirm modals** — Various UI fixes from user reports.
- **Connection errors spammed Discord** — Friendly message, only on startup or new TRaSH changes.
- **API key field appeared empty on edit** — Now shows "Leave empty to keep current key".

## v1.6.1-beta

(Superseded by v1.7.0-beta — not released separately)

## v1.6.0-beta

### Features
- **Quality items sync** — Auto-sync now detects and updates quality item changes (allowed/disallowed qualities). Previously only CFs and scores were synced.
- **Detailed Discord notifications** — Auto-sync notifications now show exactly what changed: CF names created/updated, score changes (old → new), and quality item changes (Enabled → Disabled)
- **Startup auto-repair** — On container start, resets auto-sync commit hashes (ensures all rules re-evaluate) and removes broken rules with arrProfileId=0

### Bug fixes
- **Quality items not applied** — Quality item rebuild was running before the `updated` flag, so changes were never sent to Arr
- **Quality items reversed** — Update mode now correctly reverses item order to match Arr API expectations (same as create mode)
- **Spurious quality notification** — "Quality items updated" no longer shown when nothing actually changed

## v1.5.0-beta

### Features
- **Debug logging** — Enable in Settings to write detailed operations to `/config/debug.log`. Logs sync, compare, auto-sync, and UI actions. Download button for easy sharing when reporting issues.
- **Compare: sync history awareness** — Compare uses Clonarr sync history to accurately identify which score-0 CFs were deliberately synced vs unused defaults. Works best with profiles synced via Clonarr.
- **Auto-sync per-profile toggle** — Enable/disable auto-sync individually for each profile directly from Sync Rules & History. Global toggle removed from Settings.
- **Auto-sync error visibility** — Failed auto-sync rules show error badge with tooltip in Sync Rules

### Improvements
- **Settings: auto-sync clarification** — Description explains that auto-sync triggers on TRaSH pull changes, not on a fixed schedule
- **Settings: active rules moved** — Auto-sync rules managed under Profiles → TRaSH Sync instead of Settings
- **Compare: info note** — Visible warning about score-0 limitations for profiles not synced via Clonarr

### Bug fixes
- **Compare: score-0 CFs** — CFs synced with score 0 via Clonarr now correctly shown as "in use"
- **Sync: case-insensitive BuildArrProfile** — Score assignment no longer fails for mixed-case CF names

## v1.4.0-beta

### Features
- **Profiles tab reorganized** — Three sub-tabs: TRaSH Sync, Profile Builder, and Compare
- **Compare Profiles redesigned** — Uses TRaSH CF groups with per-group status badges, only flags actual errors (wrong scores on active CFs, missing required CFs)
- **Compare: auto-sync from Compare** — Sync fixes and enable auto-sync directly from comparison results
- **Auto-select instance** — When only one instance per type exists, automatically selected across all functions
- **Auto-sync rule auto-update** — Existing auto-sync rules automatically updated with new selections when you re-sync

### Improvements
- **Compare: smart verification** — Optional CFs with score 0 are not flagged as errors, exclusive groups (Golden Rule, SDR) verified correctly
- **Compare: "Extra in Arr"** — CFs not in the TRaSH profile shown with removal option
- **Sync Rules & History** — Visible in TRaSH Sync tab with auto-sync badges and re-sync/remove buttons
- **Profile Builder** — Moved to dedicated tab with description and prominent Create/Import buttons
- **Consistent status display** — All instance selectors show Connected/Failed/Not tested uniformly
- **Descriptions** — Added tab descriptions for TRaSH Sync, Profile Builder, and Compare

### Bug fixes
- **Compare: HTML rendering** — TRaSH descriptions now render HTML correctly (was showing raw tags)
- **Compare: category colors** — Group cards show colored left borders matching TRaSH categories
- **Maintenance cleaned up** — Only Cleanup and Backup/Restore remain (Compare moved to Profiles)

## v1.3.0-beta

### Features
- **TRaSH JSON export sort order** — Matches TRaSH convention (grouped CFs by score, Tiers, Repack, Unwanted, Resolution)
- **Case-insensitive CF matching** — Handles name mismatches like HULU/Hulu across sync, compare, and single-CF operations
- **Builder: formatItems group display** — CFs in formatItems shown in their TRaSH group with Fmt state (e.g. Audio in SQP-3 Audio)
- **Variant dropdowns with templates** — Golden Rule and Misc variants auto-detected and visible when loading templates

### Bug fixes
- **syncSingleCF updates CF specs** — Not just score, also corrects name and specifications
- **pdHasOverrides tautology** — Copy-paste error causing override banner to always show
- **SelectedCFs deep copy** — Fixed concurrency bug in config store
- **Resync restore** — Correctly sets deselected CFs to false (not just selected to true)
- **Resync loads sync history** — Synced Profiles section now appears immediately in Maintenance

## v1.2.0-beta

### Features
- **Sync view refactored to TRaSH groups** — Replaced custom category grouping with TRaSH CF groups (matches Notifiarr's approach)
- **Group toggles** — Include/exclude groups from sync, required CFs shown with lock icon
- **"All" toggle** — Bulk toggle for optional groups with 3+ CFs
- **Group descriptions** — TRaSH descriptions visible when expanded, bold amber warnings
- **Cutoff override dropdown** — Select from allowed quality items, TRaSH default, or "Don't sync cutoff"
- **Profile Builder: "Add more CFs"** — Search field with live filtering and "Clear All" button
- **Instance connection status** — Quality Size, File Naming, Maintenance tabs show actual connection status
- **Tab persistence** — Last selected tab saved to localStorage
- **Resync from Maintenance** — Opens profile detail with previously synced optional CFs restored from sync history

### Bug fixes
- **Sync engine fix** — Group toggles now actually affect dry-run/sync (required CFs from disabled groups properly excluded)
- **Custom cutoff values** — Now correctly sent to backend (was broken before)
- **CI hardening** — GitHub Actions pinned to commit SHAs, removed redundant lowercase step

## v1.1.0-beta

### Features
- **Profile Builder refactored to TRaSH group system** — Group-based model replacing per-CF Req/Opt/Opt★ categories
- **Three-state CF pills** — Req (green), Opt (yellow), Fmt (blue) with click-to-cycle
- **Group-level state controls** — Set all CFs in a group at once via header pills
- **Golden Rule fix** — Only selected variant enabled (HD or UHD), not both
- **TRaSH JSON export** — Strict format matching TRaSH sync expectations
- **Group includes export** — Optional checkbox shows `quality_profiles.include` snippets
- **File Naming redesign** — Media server tabs (Standard/Plex/Emby/Jellyfin), instance selector, combined info boxes
- **Profile Builder spec** — Complete specification document for the group system

## v1.0.0-beta

### Features
- **Profile sync** — Sync quality profiles from TRaSH Guides to Radarr/Sonarr instances
- **Profile Builder** — Create custom quality profiles with CF selection and scoring
- **Quality Size sync** — Sync quality size limits from TRaSH Guides
- **File Naming sync** — Apply TRaSH recommended naming conventions
- **Multi-instance support** — Manage multiple Radarr/Sonarr instances
- **Custom CFs** — Create and manage custom format definitions
- **Maintenance tab** — View synced profiles, resync, and manage sync history
- **API key security** — Keys masked in all API responses, git flag injection prevention
- **Docker-native** — Go + Alpine.js, port 6060, Alpine-based
