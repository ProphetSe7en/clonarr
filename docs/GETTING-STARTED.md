# Getting Started

From a fresh install to a synced profile, then the things most people set up next.

## 1. Create your login

Open `http://your-host:6060`. On the first visit Clonarr asks you to create an admin account. By default, devices on your own network skip the login page after that; see [Authentication and security](AUTHENTICATION.md) to change it.

The TRaSH-Guides data downloads by itself on first start. The status at the bottom of the sidebar shows when it is ready.

## 2. Add your instances

Go to **Settings > Instances** and add each Radarr and Sonarr: a name, the URL (for example `http://192.168.1.10:7878`) and the API key from Radarr or Sonarr under Settings > General. Click **Test** to check the connection, then save.

The switch at the top of the sidebar moves between Radarr and Sonarr. When you have more than one instance of a type, each page has an instance picker.

## 3. Sync your first profile

1. Go to **Profiles > Add Profiles**. Each card describes a TRaSH-Guides profile and what you get from it.
2. Click **Use this profile**. The profile editor opens and shows every custom format and score in the profile.
3. Click **Apply & Sync**. Pick a name for the profile in Radarr or Sonarr, and choose what to do with custom formats and scores that are already there.
4. Click **Dry Run** to see exactly what will be created and changed, then **Apply**.

The profile now shows under **Profiles > Manage Profiles**, and every sync is recorded under **History**, where you can roll back.

## 4. Change a profile

Open the profile from **Manage Profiles** (the pencil icon). Without anything else you can:
- change any score, the cutoff, language, minimum scores and upgrade settings;
- turn optional custom formats on or off;
- add your own custom formats from the **My custom formats** tab.

To add TRaSH-Guides custom formats that are not part of the profile, or remove ones that are, click **Customize this profile** first.

Then:
- **Apply** saves the change in Clonarr and sends it on the next sync;
- **Apply & Sync** sends it to Radarr or Sonarr right away;
- **Dry-run** shows what would change without writing anything.

Your changes are kept on the sync rule. When the guide updates the profile, your changes stay on top.

## 5. Your own custom formats

On the **Custom Formats** page, click **Create** to make a custom format from scratch, or **Import** to bring one in from an instance or as JSON. To start from a TRaSH-Guides custom format, open it and clone it. You can put your own formats in your own categories. They appear in the profile editor under **My custom formats**.

## 6. Keep profiles up to date

**Settings > Auto-sync** decides how often Clonarr checks for guide updates (every 24 hours by default) and what happens when it finds one:
- **Apply automatically** (default): profiles with auto-sync on are updated right away.
- **Just notify me:** you get a notification and an "updates available" flag, and apply it yourself.
- **Wait before applying:** the update is applied after a delay you choose.

You can also have Clonarr check whether someone changed a profile directly in Radarr or Sonarr. That check is off until you turn it on on the same page.

Auto-sync is switched on or off per profile on **Manage Profiles**, and can be paused for a whole instance. Profiles with auto-sync off still get the "updates available" flag.

To be told when something happens, add Discord, Gotify, Pushover, ntfy or Apprise under **Settings > Notifications**, and choose which events each one gets, including Upgrade Search and automatic rename runs.

## 7. Copy a profile to another instance

On **Manage Profiles**, use **Clone** on a profile to copy it, with all your changes, to another instance of the same type, or to the same instance under a new name. If a profile with that name already exists there, you can update it (with a preview first) or give the copy another name.

## Sharing and importing files

Clonarr reads several kinds of files, and each kind is imported in one place. If you open a file in the wrong place, the dialog tells you what the file is and offers a button that opens the right place with the file filled in.

| File | Made by | Import it in |
|---|---|---|
| Sync rule | **Export** on a sync rule, or **Share** in the Scoring Sandbox | **Profiles > Import rule** |
| TRaSH-Guides profile, Profile Builder export or Recyclarr config | TRaSH-Guides, **Advanced > Profile Builder**, Recyclarr | **Advanced > Profile Builder > Import** |
| Score config for testing | Older Scoring Sandbox shares | **Advanced > Scoring Sandbox > Share / Load for testing** |
| Custom format (JSON) | TRaSH-Guides or another Clonarr | **Custom Formats > Import > From JSON** |
| Clonarr backup | **Tools > Maintenance > Backup & Restore** | **Upload** on the same page |

An imported sync rule works like a rule you made yourself, and it follows the guide. A profile imported in Profile Builder is saved as a fixed copy. It has only the formats listed in the file and does not change when the guide changes. A profile that already exists in Radarr or Sonarr is not imported from a file. Use **Profiles > Compare and adopt** for that.

## Quality sizes

**Media Management > Quality Definitions** sets the file size limits per quality on Radarr and Sonarr v4: the guide's values, or your own per quality.

Sonarr v5 keeps sizes on each quality profile instead. For those profiles the profile editor has a **Quality size** tab where you choose where the sizes come from:

- **Off** (default): Clonarr writes no sizes and leaves whatever the profile has.
- **Follow the guide:** use the size set TRaSH-Guides names for this profile, for example the anime sizes for an anime profile. The tab shows which set that is. If the guide later moves the profile to a different set, the next sync writes the new numbers. A profile you imported or built yourself has no set named for it, so it gets the series sizes.
- **A named set** (series, anime, or one you saved yourself): fixed numbers that stay put until you change them.

Any single quality can be set to Custom with your own three numbers, while the rest keeps following the chosen source. The table shows what Sonarr has now next to what Clonarr will write, so you can check before you sync.

## Naming

**Media Management > Movie Naming** (or **Episode Naming** on Sonarr) shows the guide's recommended folder and file names, including Plex, Emby and Jellyfin variants, next to what your instance uses now. Pick a scheme and sync it. Each naming format can also be kept in sync automatically, so you hear about or get guide changes to it.

Changing the naming scheme affects how Radarr and Sonarr name files from then on. Files you already have keep their names until they are renamed, see the next section.

## Rename your files

**Media Management > Rename** shows every Radarr or Sonarr instance on one page, one row each, with its last check and when automatic rename runs next. Click a row to open it.

**Check files** asks Radarr or Sonarr which files and folders would get a new name under your current scheme and lists them, old name next to new. The check renames nothing. A title filter checks only the titles that contain it, and **Find** shows which titles match.

Tick what you want and click **Rename picked**. The rename goes through Radarr or Sonarr and runs in the background. Clonarr logs every old name, including subtitles and other extra files renamed along with a movie or episode when it can see them, because Radarr and Sonarr cannot give an old name back.

Some changes are marked **Look first**, for example an item whose folder has another ID or year than in Radarr or Sonarr, a file whose new name points to another episode, or an episode title that would become "TBA". They are not ticked unless you tick them yourself.

**Automatic rename** in the open row runs daily, weekly or monthly at a time you choose, with a limit per run. You can choose what it renames (folders and files, files only, folders only, or on Sonarr only episode titles that were TBA), limit it to titles containing a filter, and leave folders alone whose names only differ in capitals or punctuation. An automatic run never renames what is marked Look first.

**Check all** checks every instance of the app; **Show** on an instance's row lists what its check found. **Rename all** then shows how many each would rename and asks before it starts. After a naming change, the Naming page offers to check your files, so you see what the new scheme renames before anything happens.

## Upgrade Search

**Media Management > Upgrade Search** searches your library for better releases a few at a time, until everything has been searched, then starts over. Each movie or series it searches gets a tag in Radarr or Sonarr, so it carries on where it left off. Every instance of the app is on the page, one row each; click a row to open it.

1. Open **Settings** and choose how many to search per run, what to search (everything, below cutoff or missing), and any filters such as tags, profiles, monitored or a title filter; **Manage** next to Only tags, Not with tags and Profiles opens a list to pick from. The **?** next to each setting explains it. **Copy settings from** fills the form from another instance. Save.
2. **Next run** lists what the next run would search, and why anything is held back.
3. **Search now** runs it. Each search is waited for before the next starts. **History** shows what was searched, what was grabbed, the score before and after, and whether it imported. **Search all now** starts every instance that is set up, one after the other.
4. To run it on a schedule, tick **Automatic** and pick the hours between runs. Add a **Starting at** time to keep the runs on fixed times of day, for example 12:00 every 4 hours runs at 12, 16, 20, 00, 04 and 08. Set **Don't run** from and to times to keep automatic runs out of the hours you want left alone, such as the evening when Plex is busy: no automatic run starts then, and one still going stops before its next search and leaves the rest for the next run. Search now is not held back.

**Order** decides what goes first in a turn: by name, date added or lowest custom format score. Tick **Not allowed first** to search first the movies or series with a file whose quality the profile does not allow, or with a custom format scored -10000 or lower. On Sonarr, **Season threshold** searches season by season, only the seasons with at least that share of their episodes monitored.

Every search goes to all the indexers of the instance, and many indexers limit searches per day. Start small: a few per run and several hours between runs. Only one instance searches at a time: an automatic run that is due waits its turn, and **Search now** on another instance waits until the running search is done.

## Overview

**Overview**, first under Library in the menu, shows what your library holds per instance in cards: totals, what is missing, resolution, source, HDR and Dolby Vision, audio, how many files are below the minimum score, recent Upgrade Search runs, and when automatic rename runs next. **Customize** picks which cards you see.

## Backup & Restore

**Tools > Maintenance > Backup & Restore** keeps backups of each Radarr and Sonarr instance and of Clonarr itself in `/config/backups`, and restores them.

**What a backup of an instance holds:** its quality profiles, custom formats, naming and quality sizes, and Clonarr's sync rules for its profiles. Movies, series, history, indexers, download clients and the other Arr settings are not in it. Radarr's and Sonarr's own backup (System > Backup) covers those, so keep that on as well.

**What a backup of Clonarr holds:** its settings, your instances with their API keys, sync rules and their history, your own custom formats and groups, imported profiles, Upgrade Search and rename settings, the Overview cards and the Scoring Sandbox. Your login is never in it. Because it holds the API keys, keep downloaded files somewhere safe.

**When backups are taken:**
- **Backup now** on a row saves one at once.
- The **Schedule** takes a backup of every instance with **Scheduled** ticked, every 24 hours at 03:00 unless you change it. A backup that holds the same as the newest one is not saved again, so the backups you keep are different versions, not one per day. Each row shows how its last scheduled backup went.
- Clonarr backs itself up a few minutes after any of its settings change.
- **Keep** decides how many are kept of each, 10 by default. For Clonarr itself, that many automatic backups are kept and that many others, so automatic ones never push out one you took by hand.
- To hear about it, turn on **Scheduled backup failed** or **Scheduled backup saved** for a notification agent under Settings > Notifications.

**Restoring an instance:**
1. Click **Restore** on its row and choose a backup, or upload a file. A backup of another instance of the same app works too, so you can copy one instance's setup to another.
2. The preview lists every profile and custom format, plus naming and quality sizes, with what differs from the instance now. Items that are the same are not ticked. Nothing is removed unless you tick it under **Also remove custom formats that are not in this backup**.
3. For a profile a sync rule manages, choose:
   - **With its sync rule:** the rule's settings from the backup, auto-sync included, synced on today's guide. A score TRaSH changed since then comes in as the guide has it now.
   - **Exactly as in the backup:** the profile as it was. Auto-sync is turned off for its rule, so the next sync does not change it back. When you undo a restore, the rule instead goes back to how it was before that restore.
4. **Restore** asks you to confirm. It saves a backup of the instance as it is first, marked **Before a restore**, and then writes. To undo, restore that backup.

**Restoring Clonarr:** **Restore** on the Clonarr row shows each part with what it changes: settings, instances and sync rules; own custom formats; imported profiles; Upgrade Search and rename settings; and the Scoring Sandbox. The ticked parts are replaced by the backup's. Login, trusted networks and proxies, and URL base stay as they are now. A restore changes only Clonarr: sync rules reach Radarr and Sonarr at their next sync. Clonarr saves a backup of itself first, so this can be undone too. Reload the page afterwards.

Take a backup before you use the cleanup tools under Maintenance, such as deleting unused custom formats.
