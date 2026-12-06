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

To be told when something happens, add Discord, Gotify, Pushover, ntfy or Apprise under **Settings > Notifications**, and choose which events each one gets.

## 7. Copy a profile to another instance

On **Manage Profiles**, use **Clone** on a profile to copy it, with all your changes, to another instance of the same type, or to the same instance under a new name. If a profile with that name already exists there, you can update it (with a preview first) or give the copy another name.

## Quality sizes

**Media Management > Quality Definitions** sets the file size limits per quality on Radarr and Sonarr v4: the guide's values, or your own per quality.

Sonarr v5 keeps sizes on each quality profile instead. For those profiles the profile editor has a **Quality size** tab where you choose where the sizes come from:

- **Off** (default): Clonarr writes no sizes and leaves whatever the profile has.
- **Follow the guide:** use the size set TRaSH-Guides names for this profile, for example the anime sizes for an anime profile. The tab shows which set that is. If the guide later moves the profile to a different set, the next sync writes the new numbers. A profile you imported or built yourself has no set named for it, so it gets the series sizes.
- **A named set** (series, anime, or one you saved yourself): fixed numbers that stay put until you change them.

Any single quality can be set to Custom with your own three numbers, while the rest keeps following the chosen source. The table shows what Sonarr has now next to what Clonarr will write, so you can check before you sync.

## Naming

**Media Management > Movie Naming** (or **Episode Naming** on Sonarr) shows the guide's recommended folder and file names, including Plex, Emby and Jellyfin variants, next to what your instance uses now. Pick a scheme and sync it. Each naming format can also be kept in sync automatically, so you hear about or get guide changes to it.

Changing the naming scheme affects how Radarr and Sonarr name files from then on. Existing files are only renamed if you rename them in Radarr or Sonarr.

## Before you clean up

**Tools > Maintenance** can back up the custom formats and profiles of an instance to a file and restore them. Take a backup before you use the cleanup tools there, such as deleting unused custom formats.
