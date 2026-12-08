# Changelog

What changed in each release of Tart Oven, newest first.

A few terms appear throughout:

- **Guest** — a virtual machine running under Tart Oven.
- **OCI image** — a macOS image downloaded from a registry. You pull it once and
  clone local VMs from it; you don't run the image itself.
- **Guest agent** — a small helper that ships inside the official macOS images. It
  lets Tart Oven run commands inside a guest without SSH, keys, or guest networking.
- **MDM / Jamf Pro** — the system that manages enrolled Macs. Tart Oven can prepare
  a VM for enrollment and report whether a guest is enrolled.

## 2.5.0 (2026-12-08)

### Added

- **Busy port fallback.** If another program uses Tart Oven's port when it starts (9000 on a fresh install), Tart Oven now takes the next free port and saves it in **Configuration**, so the installer's dashboard and `tart-oven open` use it. A port you give with `-listen` is never changed, and a Tart Oven already running on a port is never moved.
- **`tart-oven uninstall [--all] [--yes]`.** Run `sudo tart-oven uninstall` to remove Tart Oven and keep Tart and your VMs. Add `--all` to also delete every VM and the image cache. See [Uninstall Tart Oven](README.md#uninstall-tart-oven).
- **Enrolling status.** While a VM is being enrolled, its **MDM** cell shows an orange **Enrolling**. It returns to the result of the check when the enrollment ends.

### Changed

- **The uninstall script is gone.** `scripts/uninstall-tart-oven.sh` is replaced by the command above. The old "Reset settings" and "Delete Tart Oven + Tart" levels no longer exist: Tart itself is never removed.
- **The installer waits for the server before it opens the dashboard,** instead of waiting a fixed 5 seconds.

## 2.4.2 (2026-12-02)

### Added

- **VoiceOver is closed at login on base VMs and their clones.** When **Enable Auto-Enrollment Capabilities on Base VM** finishes, it installs a small login helper (`/Library/LaunchAgents/com.tartoven.voiceover-off.plist`) that closes VoiceOver a few seconds after each login. Auto Enroll starts VoiceOver itself when it needs it. To add the helper to a base VM prepared earlier, run the helper script on it again.
- **A countdown popup while Auto Enroll waits.** Tart Oven lets a new VM settle for 90 seconds after it starts before it enrolls. During that wait the VM shows "Enrollment process starting in N seconds, please wait...", and the popup goes away when enrollment begins.
- **MDM Ready tag.** The VM where **Enable Auto-Enrollment Capabilities on Base VM** finished shows an **MDM Ready** tag in the dashboard. It needs Display Jamf-related features turned on.
- **Auto Enroll tag.** A VM whose auto-enroll flag is on (set when you create it, or in Edit VM) shows an **Auto Enroll** tag until the flag is turned off or the VM has booted and enrolled. It needs Display Jamf-related features turned on.

### Fixed

- **Auto Enroll no longer stops at the "tart-guest-agent wants access to control VoiceOver" prompt on macOS 27.3.** When a VM asks for that permission at any point during enrollment, the script now presses Allow and carries on. Before, it stayed stuck on the prompt and ended with "enrollment did not complete".
- **Auto Enroll waits for slow VMs instead of giving up.** A fresh clone can take a minute or more before VoiceOver answers, and macOS dialogs can stall it for a while. Tart Oven now lets a VM run for 90 seconds after it starts before it begins enrolling (the Activity log says so). The script also waits up to about 2.5 minutes for VoiceOver, up to 90 seconds for the VM's login session and for a lock to clear, and 40 seconds for the install sheet and the unsigned-profile warning. It restarts VoiceOver once if it stops answering.
- **Auto Enroll tries again by itself.** If a run ends without enrolling, Tart Oven restarts the VM and runs the script again, up to three runs in total. The Activity log says when it does.
- **The Activity log now shows the script's messages in the order they happened.** Lines such as "pressing Allow" used to appear at the end.

## 2.4.1 (2026-11-30)

### Added

- **Auto Enroll VM works on macOS 27.3 and later.** The enrollment script now drives System Settings through VoiceOver on those guests, because macOS 27.3 hides the Device Management pane from other scripts. It adds the profile from the Desktop, goes through the install screens, and for the length of the install it switches one macOS authorization right to allow so no admin password has to be typed. The original is saved first and restored when enrollment ends, also on failure. macOS 27.2 and earlier use the same script as before.
- **Auto Enroll stops with a clear message when the VM's screen is locked.** On macOS 27.3 a VM that starts with nobody at the screen can lock itself, and the enrollment script cannot drive a locked screen. It now says so ("the VM's screen is locked") instead of failing in a later step. Unlock the VM and run Auto Enroll again.
- **Base VM preparation for macOS 27.3 and later guides you with popups on the VM.** **Enable Auto-Enrollment Capabilities on Base VM** now asks for the three one-time steps VoiceOver needs (tick the AppleScript option in VoiceOver Utility, dismiss the welcome window, click Allow) and moves on as soon as each is done. **Check compatibility** reports Accessibility from that VoiceOver setting on 27.3 and later. The popups follow the order of the actions: the welcome window step says it can take 30 seconds and waits for **Done**, and the Allow popup appears when the prompt is due. Auto Enroll now always stops VoiceOver when it finishes, also when it was already running.

### Changed

- **The activity log shows download and install progress on one line.** An IPSW download and the macOS install used to add a new line for every percent. The percentage now updates in place, so the log stays short. Other lines are untouched.
- **The guest agent package no longer carries your Developer ID.** Tart Oven used to re-sign the agent binary and sign the package with your own certificates. The package is now always unsigned and the binary keeps its upstream signature from Cirrus Labs, Inc. `sudo installer` and **Install Agent** work as before. Installing it over a running agent needs a guest restart, and the agent's developer identity changes, so run **Enable Auto-Enrollment Capabilities on Base VM** again on base VMs prepared with the old agent.

### Fixed

- **Deleting a VM no longer holds the browser open.** A delete that takes longer than a minute now answers "still being deleted" and finishes in the background. The VM row updates when it is done. Bulk delete reports how many VMs are still deleting.
- **Auto Enroll no longer asks for a System Events permission on macOS 27.3 and later.** The first step looked at the front app through System Events on every macOS version, which showed an Allow prompt on VMs prepared with the new base VM script. It now uses a check that needs no permission.
- **The base VM script no longer waits forever for the VoiceOver Allow prompt.** VoiceOver starts at login on a prepared VM and ignores the AppleScript setting until it is restarted, so the script's check failed at once and the prompt never appeared. The script now restarts VoiceOver, and Auto Enroll restarts it once if needed.
- **A deleted VM leaves the list at once.** Before, a VM could stay in the Dashboard if `tart list` failed right after the delete, until the next refresh.
- **Delete steps show in the Tart logs.** Each `tart delete` logs how long it took, or why it failed. A delete still running logs a line every minute. Storage mounting and unmounting is logged too. A `tart list` timeout now says so, instead of "storage unmounted?".
- **Auto Enroll opens Device Management on macOS 27.3 and later.** The enrollment script opened the old Device Management pane ID, which now shows Printers. It now picks the pane by the guest's macOS version.

## 2.4.0 (2026-11-22)

### Added

- **Run an Xcode build in a VM.** `tart-oven run-app <VM> <App.app>` copies a built app into the VM's shared folder, starts it in the VM's logged-in session, and prints the first few seconds of its output. Add it as a Build post-action in the scheme, and Command-B runs the app in the VM. The VM user must be logged in at the console. No debugger is attached. The README explains the setup.
- **Read a VM's crash reports.** `tart-oven crash-reports <VM> [app]` lists the reports in the VM's `~/Library/Logs/DiagnosticReports`, newest first, optionally for one app. `tart-oven crash-report <VM> <file>` prints one report. Nothing in the VM is changed.

## 2.3.1 (2026-11-13)

### Added

- **Delete several VMs at once.** Click a VM row to select it. **Command**-click adds or removes a row, and **Shift**-click selects the rows between the last clicked row and this one. A red trash icon appears left of **+ Create VM**. It asks once, listing the VMs and their snapshots, then deletes the selected stopped VMs. Running or busy VMs are skipped, and any that fail stay selected.

### Changed

- **Auto-enroll handles the Siri setup panes.** On macOS 26.6 the Setup Assistant asks about Siri, Siri improvements and a Siri voice, and Continue stays disabled until a choice is made, so the script used to stall. It now unchecks **Enable Ask Siri**, picks **Not Now** for audio sharing, and lets Setup Assistant choose the voice.
- **Auto-enroll shows progress on the VM screen.** A small notice appears at the top of the guest screen while enrollment runs, then reports **Enrollment complete** or **Enrollment failed**. It does not take keyboard focus or block clicks.

### Fixed

- **Run with arguments reflects the VM.** The window now opens with the VM's own **Start suspendable** setting, so **Suspendable** is on, and it stays locked on while that setting is on, since the server always starts such a VM suspendable. While Suspendable is on, **No audio** is forced on and greyed out, because a suspendable run has no audio. Turning Suspendable off gives back your earlier No audio choice.

## 2.3.0 (2026-11-07)

### Added

- **Internet column.** The VM table shows whether each guest can reach the internet, in the same style as the **Access** column: green **OK**, red **KO**, or grey when it has not been checked yet. Hover a red **KO** for the reason. Tart Oven asks the guest to fetch Apple's captive-portal page, the one macOS itself uses, so a Wi-Fi sign-in page or a filtering proxy that answers instead counts as offline. If the check can't run at all, for example because the guest has no agent or SSH, it stays grey rather than claiming the guest is offline. A stopped VM keeps its last result, faded. The column is sortable, and **VM details** has an **Internet** row.
- **Automatic checks.** Tart Oven re-checks every running VM's Agent, SSH, Internet, MDM and Info on its own, like **Refresh info**. Set how often in **Configuration → Tart Settings → VM info refresh interval (s)**: 120 by default, 0 turns it off, 86400 at most.
- **Start suspendable, per VM.** Each VM has its own **Start suspendable** setting in **Edit VM**, and you can turn it on when creating or cloning in **Create / clone VMs**. It is off for new VMs. **VM details** shows it.
- **Scheduler suspend.** **Configuration → VM Scheduler → Suspend mode** makes the scheduler start its VMs suspendable, suspend them when their run window ends, and resume them on later runs instead of booting them again. A VM that can't be suspended is stopped as before.
- **Jamf School enrollment profiles** (pull request #18). **Add Jamf Server** now offers **Pro** or **School**. For School, enter the network and location IDs; Tart Oven downloads an enrollment profile from your tenant and copies it to a VM or uses it for auto-enroll. Each download creates a new device identity in Jamf School, so keep School out of the "copy to a base VM, then clone" workflow. Tart Oven protects the identity: the server address must be `https://`, the profile must come from that same host, it is sent to the guest without appearing in any command line on the Mac, and the copy is checked by checksum. Auto-enroll set to **None** never reuses a signed profile, or one with a device identity, that Tart Oven did not put on that same VM; a clone of a base VM that holds one stops with a message asking you to choose a Jamf server profile. If you close the page while a copy runs, it still finishes.

### Changed

- **Play, Pause and Stop buttons.** Each VM on the Dashboard has three icon buttons instead of **Run** and **Stop**: **Play** (blue) starts the VM or resumes a suspended one, **Pause** (orange) suspends it, and **Stop** (red) shuts it down, or quits a suspended VM fully by discarding its saved memory. **Pause** is greyed out for a VM that was not started suspendable; hover it for why. **Suspend VM** is gone from the **⋯** menu.
- **Auto enroll is faster with Jamf School.** The script waited about 2 minutes for a word that the Jamf School profile window never shows, before it clicked **Install**. It now also recognises that window by its buttons, so it goes on as soon as the window is ready. The wait still ends at the same limit as before.
- **The VM table fits narrow windows.** **Name** and the action buttons stay in place while the other columns scroll sideways, with a shadow on the side that has more columns. Drag the line at the right edge of a column title to resize it, or double-click it to reset. Widths are remembered in this browser. The **Actions** column is only as wide as its buttons, and **Timer** now comes before **Last run** and **Snapshots**.
- **Start VMs suspendable is no longer a global setting.** It is gone from **Tart Settings**. If it was on, every existing VM keeps starting suspendable through its own setting; if it was off, nothing changes.
- **Auto enroll shows a warning sign.** In **Create / clone VMs** and **Edit VM**, the auto enroll field has an orange warning sign instead of a **?**: the feature is experimental. Click it for what it needs.
- **Prepare VM for Jamf is two numbered steps.** **1 Jamf Server Profiles** and **2 Enable Auto-Enrollment Capabilities on Base VM** each sit in their own card, so the script on the base VM, which auto enroll needs, is no longer easy to miss. Copying a profile to a VM manually moved below them as an optional card: auto enroll doesn't need it. Step 2 walks you through three buttons in order: **1. Prerequisites**, **2. Check compatibility**, **3. Run accessibility script**.
- **Check compatibility checks the language.** It now also shows **Language**: green for English in any region (US, UK and so on), red for any other language, with the code the VM reports. Auto enroll finds buttons by their English names, so it only works on an English VM; **1. Prerequisites** says so too.
- **The Helper Guide describes the right Jamf workflow.** It no longer says to copy a profile to the base VM before cloning. Add your servers, run the script once on the base VM, then choose a server under **Auto enroll at first boot** when you clone.
- **Settings are easier to scan.** In every **Configuration** section, the switches sit together in their own group, apart from the text fields. A switch that turns a group of fields on (**Allow AI agents to lease VMs**, **Serve over HTTPS**, **Provision this VM automatically**) comes first. **Guest provisioning** in **Create from IPSW** is a card of its own, and **VM details** shows each section as a card.
- **Add-Ons.** **Display Jamf-related features** and **Display agentic AI features** have a section of their own, right below **Server Settings** in **Configuration**. **Launch at login** and **Check for Tart Oven updates** stay in **Server Settings**.
- **Fields that need a switch wait for it.** The daily start and stop times are greyed out until **Limit scheduler to daily hours** is on (the switch now sits right above them), the certificate and key files until **Serve over HTTPS** is on, and the lease settings until **Allow AI agents to lease VMs** is on. Their values are kept.
- **Advanced settings are folded away.** **Tart binary path** and **Custom run arguments** (Tart Settings), **Status command** (SSH & Commands) and **Log file path** (Server Settings) sit under a collapsed **Advanced** heading in their section. Click **Advanced** to show them.
- **Save configuration follows you.** While there are unsaved changes, the **Save configuration** bar stays at the bottom of the window with an orange **Unsaved changes** note, so you don't have to scroll down to save.
- **Every option is a switch.** Random MAC, Random serial, Start suspendable, Same as VM name, Remove (custom SSH user or password), Include betas and Allow untrusted or HTTP registry use the same switches as the rest of the app.
- **Guest provisioning waits for its switch.** Its fields are greyed out until **Provision this VM automatically** is on.
- **Help to find the Jamf enrollment values.** Next to the **Jamf Pro** and **Jamf School** selector, a button shows the help for the chosen type. **How to get an enrollment invitation ID** (Jamf Pro) gives a copyable Terminal recipe that asks for your Jamf Cloud address prefix, username and password, then prints a reusable, non-expiring invitation ID and its enrollment URL. It needs no email (SMTP) setup. **How to find enrollment information** (Jamf School) says where to find the network and location IDs.
- **Connect an AI client.** Once an agent token exists, **How to connect an AI client** is always available next to **Create agent token**. It shows a ready-to-paste command for Claude Code, the config block for Claude Desktop and other MCP clients, and a `curl` line to test the token. Right after you create a token the commands carry it; later they carry `<agent token>` to replace, since a token is shown only once. A **?** says what an agent can and cannot do.

### Fixed

- **Agent VMs see only their own shared folder.** A VM leased by an AI agent was given the whole shared folder, so it could read other agents' files and replace the guest agent installer kept there. It now gets only its own folder, which becomes the root of `host_resources` in the guest; the VM's `sharedFolder` paths in the agent API follow.
- **Agent VMs run commands as the template's user.** A clone used the default SSH user from Configuration instead of the one set on its template.
- **The row menu is no longer cut off** at the bottom of the VM table, and its top is no longer hidden behind the row's Actions cell (seen in Safari). It also now fits short windows (it scrolls if the window is shorter than the menu). From the keyboard, Enter on **⋯** opens it and moves into it, the arrow keys move between items, and Escape or Tab close it and return to **⋯**.
- **Renaming a VM no longer risks losing its details.** If Tart Oven refreshed its VM list at the moment of a rename, the renamed VM could lose its notes, tags, saved SSH password and snapshot list. A VM name with an apostrophe (such as Bob's Mac) also broke its buttons on the dashboard; both work now.


## 2.2.2 (2026-10-23)

### Fixed

- **Tart Oven now starts on Macs with an M5 Pro.** On those Macs it crashed with `SIGSEGV: segmentation violation` before doing anything, so the web server never came up after installing. A CPU-frequency library used for the performance charts failed on chips that lack an efficiency-core entry in the system registry. Tart Oven never needed that value, so the library is replaced by an inert stand-in.
- **Reloading the page no longer brings back old "finished successfully" banners.** The server remembers every finished Auto enroll, Golden image prep and Snapshot task, and each reload announced all of them again, stacking a column of banners. Now only tasks that finish while the page is open get a banner.

## 2.2.1 (2026-10-21)

### Changed

- **Auto enroll fields no longer say "(experimental)".** A **?** beside them now explains that it is experimental, that the VM must be set to English, and that its source VM needs **Enable Auto-Enrollment Capabilities on Base VM** first.

### Fixed

- **Auto-enroll now clicks the Enrol button on guests set to non-US English.** The password dialog labels its button "Enrol" there, and the enrollment script only looked for "Enroll", so it typed the password and then timed out without confirming. If neither label matches, the task log now lists what the dialog contains.

## 2.2.0 (2026-10-16)

### Added

- **VM snapshots.** **⋯ → VM Snapshots** (or the number in the new **Snapshots** column) opens a window to create, run, restore and delete snapshots of a VM, each with a timestamp and a comment about why you took it. A snapshot is a full copy that keeps the VM's serial number and MAC address, so a VM and its snapshots never run at the same time. Snapshots are not listed as VMs and the scheduler never starts them. Restoring replaces the VM with the snapshot, and deleting a VM with snapshots asks whether to delete them too or to use one as the VM. See [Snapshots and suspend](README.md#snapshots-and-suspend).
- **Suspend and resume.** **Suspend VM** (⋯ menu) saves a running VM's memory and stops it; **Resume** brings it back in seconds. It needs the VM to be started with **Suspendable** (**Run with arguments**, or the new **Configuration → Tart Settings → Start VMs suspendable**, on for new installations and off for existing ones, because it turns off the VM's audio and entropy devices). A VM started without it can't be suspended, since Tart would save a state that can never be restored.
- **Snapshots with memory.** A snapshot of a suspended VM keeps its memory, and running it resumes at that moment. For a running suspendable VM, **Include memory** pauses it for a few seconds while the snapshot is taken.
- **Run a script in the terminal.** **Run script…** picks a `.sh` file in Finder (or drop one on the window), shows its first lines, and runs it in the VM only after you confirm.
- **The terminal shows who commands run as.** **Sending commands as: admin** names the account, with a link to change it. The window also checks which account the guest really uses and warns if it differs, for example when the account doesn't exist and the guest agent runs commands as `root`.

- **A VM's custom SSH user and password can be removed.** Before, a blank field in **Edit VM** meant "keep", so a custom value could be replaced but never taken off. Now **Edit VM** says when a custom password is set and has **Remove** boxes for the user and the password, which bring the VM back to the defaults in **Configuration**.

### Changed

- **The terminal works like a terminal.** The prompt is at the bottom, below the output; Enter runs, Shift+Enter adds a line, Up and Down bring back earlier commands, and **Stop** ends a running command.
- **Create / clone VMs also opens as a window.** **+ Create VM** on the Dashboard opens the form without leaving the page; the same form stays in **VM Management**, where the progress, **Show logs** and **Cancel** are. After you click **Create VMs** in the window it closes.
- **Tags are picked, not typed from memory.** In **Edit VM**, tags in use on other VMs appear as clickable suggestions, and a new tag typed in any capitalisation takes the spelling already in use, so `macos26` never sits beside `macOS26`. Duplicates that differ only by case are dropped.

- **The Disable audio setting is gone** from the scheduler section. Suspendable VMs have no audio anyway, and **Run with arguments** still offers **No audio** for one run. A saved Disable audio choice no longer has any effect.

### Fixed

- **sudo in the terminal no longer hangs.** Every `sudo` now either reads a password or is told never to ask, so it fails at once with a clear message. When you leave the **Custom sudo password** field blank, Tart Oven uses the VM's own SSH password, then the default one.
- **Stop in the terminal now stops the command in the VM.** Before, it only stopped waiting: the process kept running in the guest and could hold up later commands.
- **Stopping a suspended VM** now discards its saved memory instead of reporting it stopped while the memory was still there.
- A guest command that is cancelled can no longer hold the server waiting for a leftover process.

## 2.1.2 (2026-10-16)

### Fixed

- **The dashboard no longer freezes when a running VM's IP address changes.** After a network or DHCP change, the server could lock up while recording the new address: the dashboard stayed on "connecting…" with empty tables, and restarting from the dashboard did not help. It had to be stopped and started from Terminal.

## 2.1.1 (2026-10-13)

### Added

- **Uninstall script.** `scripts/uninstall-tart-oven.sh` offers a menu to reset Tart Oven's settings, delete Tart Oven, delete Tart Oven and Tart, or delete everything including all VMs. See [Uninstall Tart Oven](README.md#uninstall-tart-oven).

### Changed

- **The installer requires macOS 26 or later.** The package now refuses to install on earlier macOS versions, where creating VMs failed.

### Fixed

- **Base VM preparation no longer needs SSH.** **Enable Auto-Enrollment Capabilities on Base VM** (Run script and Check compatibility) and Auto Enroll VM's commands now go through the guest agent when the VM has one, and use SSH only when it does not. Before, they always used SSH, so they failed on a VM with the agent but no Remote Login. The standalone `scripts/prep-golden-image.sh` takes a VM name (guest agent) or an IP address (SSH).
- **Copying the enrollment profile works through the guest agent.** **Copy MDM profile** and Auto Enroll VM write the profile to the guest's Desktop through the agent when the VM has one, so they need no SSH password or IP address. They use SFTP otherwise. Through the agent, the profile (including the invitation code) is briefly visible in the Mac's process list.

## 2.1.0 (2026-10-07)

### Added

- **AI agent access.** An agent such as Claude Code can lease a disposable VM cloned from a template you approve, wait until it is ready, run commands in it, and destroy it. It has its own **Agentic AI access** section in Configuration, shown by **Server Settings → Display agentic AI features** (off by default). See [AI agents](README.md#ai-agents).
- **Agent tokens.** Named credentials that can only use the agent API, created in the dashboard or with `tart-oven token agent create <name>`. They never open the dashboard, and they need the dashboard access token to be set.
- **Leases.** Every agent VM expires (60 minutes by default, 24 hours at most) and is then stopped and deleted. The scheduler leaves these VMs alone, and the Dashboard shows an **agent** tag and the time left.
- **`tart-oven mcp`.** Serves the agent API as tools over the Model Context Protocol, for Claude Code and other MCP clients.
- **Built-in guide.** `/api/agent/guide` and `/api/agent/openapi.json` describe the API for agents.
- **Guest commands before login.** The guest agent package Tart Oven installs now serves commands from boot, so `tart exec` works while nobody is logged in; before, the agent only started after a login. Commands run as the VM's SSH user, inside that user's desktop session when they are logged in. A VM's details show **Agent starts: At boot** or **At login**. Use **Install Agent** once on a VM that has an older agent (official images start theirs at login) to switch it.
- **Extra features in the Setup Wizard.** Step 1 now has toggles for the Jamf and agentic AI features, so you can turn them on during first-time setup instead of finding them in Server Settings.
- **Local IPSW files in the Setup Wizard.** The IPSW step can now build from a restore image already on your Mac (type the path or click **Browse…**) as well as from the online list, and it does not wait for the list to load.
- **Tart Oven app.** The installer now puts **Tart Oven** in Applications. Double-click it to start the server if it was stopped and open the dashboard in your default browser, using the address and HTTP or HTTPS setting from your saved settings. It shows no window or Terminal, and only displays an alert if the server cannot start.

### Changed

- `tart-oven token revoke` now also removes agent tokens.
- The **Access token** area no longer says "A token is required to use this dashboard." while a token is active.
- The Dashboard's **OCI Images** section no longer has a **Show logs** button; the Logs tab has the same information.
- **The macOS version list loads better on slow connections.** The list is now saved on disk and reused after a restart, starts downloading in the background on a first run (before the Setup Wizard reaches the IPSW step), and keeps downloading when a slow connection outlasts a single request instead of starting over.

## 2.0.1 (2026-10-05)

### Changed

- **Get info is now Refresh info.** Besides running the status command, it
  re-checks the VM's IP, its Agent and SSH status and its MDM enrollment.
- **Refresh** (Local VMs toolbar) now runs Refresh info on every running VM,
  not just the Agent and SSH check.
- Changing a running VM's hostname runs Refresh info once the new name is
  applied, so the collected info shows it.
- In **Edit VM**, the fields that can't change while the VM runs (CPU, memory,
  disk, display, rename, new MAC and serial) are greyed out, and follow the VM
  if it starts or stops while the window is open.

- The empty Dashboard's welcome card no longer offers **Pull Base Image**; the
  Setup Wizard covers it.
- **Downloaded IPSW versions are marked.** In Create from IPSW and in the Setup
  Wizard, a macOS version already in Tart's download cache (`cache/IPSWs` in
  your VM storage path) shows **✓ Downloaded** in green, and picking it uses
  that copy instead of downloading it again. The list re-checks the folder
  each time it opens.
- Installing or updating Tart from the Setup Wizard now shows progress, then a
  green check when Tart is in place, or the reason it failed.

### Fixed

- With an access token set, panels that load once when the page opens (Tart
  guest agent, Launch at login, Security) stayed on "Loading..." if you
  signed in afterwards. Signing in now reloads the page so everything loads.

## 2.0 (2026-10-05)

So much changed since 1.54 that this release is 2.0. The highlights: a
dashboard access token and HTTPS, a redesigned Dashboard (toolbar, VM details,
per-VM terminal, Edit VM window), the bundled Tart guest agent, name templates,
a macOS version list for IPSW creation, update notifications, the `tart-oven`
command and a reorganised source tree.

### Added

- **Reworked Setup Wizard.** Step 1 really checks for an Apple silicon chip
  (it used to always say "verified") and whether Tart is installed and up to
  date, with Install and Update buttons. Step 2 lets you set the VM storage
  path and warns, without blocking, when the volume has under 40 GB free, and
  shows the server address you are using. Step 3 offers two ways to get a first
  VM, each with a short description: pull an OCI image, or build a fresh VM
  from a macOS version picked from the IPSW list. Step 4 replaces the three
  operator roles with two purposes: **Testing / Troubleshooting** (scheduler
  off, full display and audio) and **Demo / Data Generation** (scheduler on,
  scheduled VMs headless, audio off).
- **MIT License** (`LICENSE`).
- **Installer opens the right address.** After an install or upgrade, the
  dashboard opens at `https://` when HTTPS is on, using the saved listen port,
  and at `http://127.0.0.1:9000` otherwise.
- **Dashboard access token.** Configuration → Server Settings generates a token that the
  dashboard and API then require. Browsers sign in once; scripts send it as a
  Bearer token. Only a hash is stored, so a lost token is replaced, not
  recovered: rotate it in the dashboard or with `tart-oven token generate`
  (and `token revoke` to remove it). `tart-oven stop` and `restart` still work.
- **HTTPS.** Serve the dashboard over TLS with your own certificate and key, or
  let Tart Oven create and renew a self-signed one. A certificate that can't be
  loaded stops the server instead of falling back to HTTP. Changing the HTTPS
  settings reminds you to restart Tart Oven.
- A warning in Server Settings when the server listens on the network without a token
  or without HTTPS, and matching log warnings at startup.
- **New app icon** in the dashboard header, replacing the computer emoji, and
  as the browser tab icon. The title is larger and set in Helvetica Neue Bold.
  The icon is `assets/icons/tart-oven-icon-512px.png`, embedded in the binary.
- **Rename to** in Edit VM takes the same name variables as Create / clone VMs
  (`$RAND8`, `$AUTONUM`), with a **?** listing them. If the name is taken, `-1`,
  `-2`, ... is added, and names Tart can't use are refused.
- **Name template** in Create / clone VMs, replacing Name prefix, with two
  variables: `$RAND8` (8 random capital characters, as before) and `$AUTONUM`
  (the next free number: 1, 2, 3, ...). `lab-$AUTONUM` gives `lab-1`, `lab-2`;
  used alone, `$RAND8` is the default. If a VM with the same name exists,
  `-1`, `-2`, ... is added. Click the **?** beside the field for the list.
  Names with `/`, `:` or `\`, or starting with `-` or `.`, are refused.
- **Auto enroll into a chosen Jamf server.** In Create / clone VMs and Edit VM,
  the Auto enroll checkbox is now a list of your Jamf server profiles (None
  turns it off). The chosen profile is pushed to the clone and installed, so the
  template VM can stay un-enrolled and each batch of clones can join a
  different MDM. Still a one-time attempt at the next boot.
- **macOS version list** in Create from IPSW. A dropdown of installable macOS
  versions (release, size and build), loaded from AppleDB and refreshed daily;
  pick one and Tart downloads it. Betas are hidden unless **Include betas** is
  ticked. **Browse…** opens a Finder window to pick a local .ipsw instead (only
  on the Mac running Tart Oven). The IPSW path or URL box still accepts either,
  typed by hand.
- **Unsaved changes warning.** Leaving the Configuration tab with unsaved
  settings asks whether to Save, Discard or keep editing. Reloading or closing
  the page shows the browser's own warning. Typing a change and undoing it
  doesn't count.
- **`tart-oven` command** to start Tart Oven again without logging out:
  `tart-oven start`, `stop`, `restart`, `status` and `open` (start if needed,
  then open the dashboard). The package links it into `/usr/local/bin`.
  `start` re-registers the LaunchAgent, so it also recovers a job launchd
  stopped retrying.
- **Run with arguments** in a VM's **⋯** menu replaces **Run headless**. It
  opens a window with toggles for `tart run` options: display (Headless,
  Screen Sharing, Virtualization VNC), network (Shared NAT, Host only,
  Softnet), and options such as No audio, No clipboard sharing or Boot into
  recovery, plus a field for any other argument and a preview of the command.
  The choice replaces Custom run arguments for that run, Restart VM keeps it,
  and VM details shows it.
- **Hostname** option in Create / clone VMs and Edit VM. Enter a custom name or
  turn on **Same as VM name**, and Tart Oven sets the guest's computer name,
  local hostname and hostname, instead of "Admin's Virtual Machine". It's
  applied right away when the VM is running, otherwise at its next boot, and
  needs the guest agent or SSH and the guest's sudo password. When cloning
  several VMs with a custom hostname, each gets the VM's random suffix so they
  stay unique.
- **Tart GitHub** link next to **Update Tart**, and **Tart Oven GitHub** in
  Server Settings, to read each project's release notes.
- **Update notifications.** Tart Oven checks GitHub for new Tart and Tart Oven
  releases at startup and every 24 hours. When one is found, a banner appears
  in the top right: the Tart banner opens Tart Settings and highlights
  **Update Tart**, and the Tart Oven banner opens the release page. Closing a
  banner hides it until a newer version comes out or Tart Oven restarts. Turn
  each check off with **Check for Tart updates** (Tart Settings) or **Check for
  Tart Oven updates** (Server Settings). Both are on by default.
- **Tart guest agent package**, bundled with Tart Oven. Every VM sees it in
  its shared folder (Finder → My Shared Files → host_resources →
  tart-guest-agent), with a double-clickable installer script next to it. The
  new **Tart guest agent** section in VM Management shows the bundled version
  and the in-guest path, and has a Download PKG button.
- **`>_` Terminal** button on each VM, between Stop and **⋯**. Opens a window
  to run commands in that VM, with shortcuts for `jamf manage`, `recon`,
  `policy` and `checkJSSConnection` (run with sudo). It shows whether the guest agent and SSH
  are working, and remembers each VM's output, command and sudo password until
  you reload the page.
- **ⓘ VM details** button next to the **⋯** menu. Shows the VM's state, IP,
  last start and stop, uptime, hardware, guest agent and SSH status, MDM
  enrollment, last Get info output, tags and notes. Updates live while open.
- Sortable columns in the Local VMs and OCI Images tables: click a column name,
  or its ▲ / ▼ arrows, to sort ascending or descending. The choice is
  remembered.
- **+ Create VM** button on the Dashboard jumps straight to Create / clone VMs.
- **Display Jamf-related features** in Configuration → Server Settings, off by
  default. When off, Tart Oven hides Prepare base VM for Jamf and the jamf
  shortcuts in the Terminal window. Turn it on to get them back.
- **Restart VM** in a VM's **⋯** menu restarts a running VM, keeping headless
  mode or the arguments chosen in Run with arguments.
- **Auto-enroll** option in **Edit VM → Enrollment** runs the unattended MDM
  enrollment once at the next boot, then turns itself off.
- **Cancel** and **Show logs** buttons next to **Create VMs** and **Pull Image**,
  with a progress spinner while tasks run. Activity logs now show all create/pull
  progress; the inline pull output windows are gone.

### Changed

- The purpose chosen in the Setup Wizard is now saved. Before, the role cards
  only ticked boxes on the Configuration page without saving them. The older
  DevOps, Jamf and QA roles are gone.
- Shorter labels: **VM storage path** (without "TART_HOME"), **VM shared
  directory** (its ? says it appears in the guest as `host_resources`), and the
  **Timer** column (was "Time remaining"), which is also the name in VM details.
- **Help text moved into ? tips.** The small helper lines under settings fields
  (Scheduler, Tart Settings, SSH & Commands, Create / clone VMs, the Jamf
  invitation ID) are now a **?** beside the field name that opens the text in a
  popup. In **Enable Auto-Enrollment Capabilities on Base VM**, the
  requirements list moved into a **?** next to the title, leaving the first and
  last sentences below it. **Prepare VM for Jamf** has a one-line description
  again.
- **Prepare base VM for Jamf** is now **Prepare VM for Jamf**, without the intro
  text. Its placeholders read "Start a VM first", the base VM requirements
  no longer include deploying an enrollment profile, and the key-based SSH
  step is reworded to "Install Tart guest agent (or enable key-based SSH
  access)".
- **Check compatibility** no longer shows a Profile status, since a base VM
  isn't expected to have an enrollment profile.
- **IPSW field** in Create from IPSW now requires a local .ipsw file path or an
  http(s) download URL. The "latest" shortcut is no longer supported; enter the
  full path or URL.
- **Jamf features toggle** (Configuration → Server Settings) now also hides the
  Auto enroll at first boot checkbox (Clone from template) and the Enrollment
  section in Edit VM when turned off.
- **OCI pull progress** moved from inline log windows to the Activity section in
  the Logs tab. Success toasts now link to Activity.

- **Install Agent** in the **⋯** menu now installs the bundled package over
  SSH instead of using Homebrew, so it works on VMs without Homebrew.
- The SSH column is now **Access**, with separate Agent and SSH status. Each is
  checked on its own after boot and on Get info, so SSH no longer shows OK just
  because the guest agent answered. SSH shows "off" when the SSH fallback is
  turned off. A stopped VM keeps its last known status, faded. When the agent
  is OK, only the Agent status is shown, since commands don't need SSH then.
- **Edit VM** now opens in a window on the Dashboard, grouped into sections (VM
  Settings, SSH Settings, Enrollment, Tags & Notes), and also edits tags and
  notes. While the VM is running, only tags, notes, SSH credentials and
  auto-enroll can be changed; stop it to change hardware or rename it.
- The Scheduler and Refresh buttons moved into the Local VMs toolbar, next to
  **+ Create VM**. "Show running only" is now a **Show All / Show Running**
  button.
- Notification banners (top right) are now colour-coded — green for success,
  red for errors, blue for information — and have a ✕ button to dismiss them.
  Errors stay on screen for 12 seconds instead of 6.
- Sections in VM Management and Configuration can be collapsed by clicking
  their title. Each section remembers whether it was open or closed.
- Shorter Network interface hint in Configuration.
- The dark/light mode button in the header is now a sliding switch.
- The Name prefix in Create / clone VMs no longer defaults to
  "macOS-Overview-". Leave it blank to name VMs with just the random suffix.
- "Run scheduled VMs headless" in Scheduler Settings is now **Headless mode**.
- The Tart Oven version now sits next to the title in the top-left corner, and
  the VM count next to the **Local VMs** title (local VMs only, not OCI
  images). The top-right corner only shows connection status.
- Source code reorganised into folders: `cmd/tart-oven` (entry point),
  `internal/server` (split into themed files), `internal/perf`, `internal/mdm`,
  `internal/sshkey`, `internal/update`, `web/` (the UI) and `scripts/`. Build
  with `go build -o tart-oven ./cmd/tart-oven`. Still a single binary.
- More contrast in both themes. Buttons have a solid background and a stronger
  border, so VM buttons stay visible when the row is highlighted. Hovered rows
  get a light blue tint instead of grey, and borders, sections and muted text
  are easier to tell apart.
- **Refresh** button now also re-checks the guest agent and SSH status for all
  running VMs (non-busy ones), so you can see updated Access status without
  clicking Get info on each one.
- **Headless mode** and **Disable audio** in VM Scheduler now apply only to
  scheduled runs; manual runs are never affected. A per-run "Run headless" or an
  explicit --no-graphics / --no-audio in Custom run arguments still works.
- **Prioritize clean shutdown** toggle (formerly "Prioritize shutdown using SSH")
  now works via the guest agent as well as SSH — whichever answers. A VM where
  only the agent works no longer gets a hard stop every time.
- **Auto-enroll at first boot** (clone option) and **Attempt auto-enroll at next
  boot** (Edit VM) are now one-shot: the flag clears after the next boot attempt,
  whether it succeeds or fails, so it doesn't retry indefinitely.

### Fixed

- IPSW downloads (and other long Tart tasks) showed a blank line between
  every progress percentage in the Activity log. Each percentage now replaces
  the previous one, as in a terminal.
- Pressing Esc raised a page error and never reached the Pull Image window or
  the Setup Wizard, so they stayed open. Esc now closes them.
- The memory pressure in the top bar now reads **Normal**, **Warning** or
  **Critical** instead of lowercase.
- **Show Running** didn't hide the OCI Images panel, and the Helper Guide search
  didn't hide non-matching sections. The page's "hidden" style was missing.
- The Agent status could stay KO for a whole boot even though the agent was
  working. Tart Oven checked as soon as the VM had an IP, often before anyone
  was logged in (the agent only starts after login), and then stopped looking.
  It now keeps re-checking a failed Agent or SSH status for up to 5 minutes
  after boot, and Get info always re-checks the agent.
- Runs left open in History (shown as "running…" forever) after Tart Oven was
  stopped or replaced while VMs were running. They're closed at startup and
  show an "unknown" duration.
- Commands run via the guest agent that needed `sudo` never received the guest
  password on stdin, so they failed or hung. `tart exec` now gets `-i` when a
  password is given, so sudo works the same way via the agent and SSH.
- Guest commands couldn't always find their tools: over SSH `jamf` (in
  `/usr/local/bin`) was missing, and through the guest agent `shutdown` (in
  `/sbin`) was missing, which made clean shutdown fail. Both transports now use
  the same full PATH.
- Scrolling inside the VM details or Terminal window also scrolled the
  Dashboard behind it. The Edit VM window now scrolls within the screen height
  too.
- **Memory pressure** in the Performance tab and Dashboard showed Warning even on
  an idle Mac. macOS reports normal pressure as level 1, which Tart Oven read
  as a warning. It now shows Normal, Warning and Critical correctly.

### Removed

- **Linux VM option** in Create from IPSW. macOS-only IPSW creation is the only
  supported path.
- **"latest" IPSW download shortcut**. You must now provide a local file path or
  a URL.
- The Guest Commands panel at the bottom of the Dashboard, replaced by `>_`.
- The Edit a VM and Delete a VM sections in VM Management, and the separate
  Edit Tags menu item. Use **Edit VM** and **Delete VM** in a VM's **⋯** menu.
- Leftover "progress shows in Activity below" hints. Progress now appears in a
  notification banner with a link to the Logs tab.
- Several helper texts in Configuration, Edit VM and the Terminal window that
  repeated what the controls already say.
- **Auto Enroll VM (experimental)** from the **⋯** menu. Use the Edit VM
  auto-enroll checkbox or the Clone from template option instead.

## 1.54 (2026-09-20)

### Added

- **Shared (NAT)** option for **Configuration → Tart Settings → Network
  interface**. Some networks — typically enterprise Wi-Fi enforcing
  client/MAC isolation — let a bridged guest pull a DHCP lease but then
  silently drop its traffic at the access point (confirmed via a guest with
  an active `en0`, a correct IP/DNS config, and `ping`/`curl` to its own
  gateway failing with "Host is down" / "No route to host"). Selecting
  Shared (NAT) skips `--net-bridged` entirely so the guest falls back to
  tart's own default shared networking, routed out through the host instead
  of appearing as a second device on the wire. Guests lose their own
  LAN-reachable IP in this mode.

### Fixed

- Duplicate `--net-bridged` breaking guest networking. `tart run` treats
  `--net-bridged` as a repeatable flag, so a user-supplied `--net-bridged=...`
  in Custom run arguments was being applied *in addition to* the interface
  Tart Oven already auto-detects from **Network priority**, bridging the
  guest onto the same physical interface twice and leaving it without
  internet access. Tart Oven now skips its own auto-detected `--net-bridged`
  whenever Custom run arguments already supplies one. Also fixed the
  Configuration hint that suggested adding `--net-bridged="Wi-Fi"` there in
  the first place.

## 1.53 (2026-09-16)

### Added

- Guest provisioning for macOS 27+ in Create from IPSW. Seeds a fresh guest's
  account (full name, username, password, auto login, remote login) on first
  boot using `--provisioning-opts`. Per create only, not saved. Skipped for
  clones, OCI pulls, and Linux guests. Requires host macOS 27+ and a tart
  build that supports the flag.

### Fixed

- Auto enroll script failing on macOS 27. The redesigned System Settings
  sidebar broke the click used to find the "+" (add profile) button. Now
  located by on screen position instead of click order, which works on both
  macOS 26 and 27. Also fixed the Enroll/Cancel prompt clicking the wrong
  button.
- Guest agent install failing with "sudo: a password is required". The
  Homebrew formula runs its own internal `sudo` call with no way to supply a
  password. Fixed with a scoped `SUDO_ASKPASS` helper.
- Guest commands taking up to 30 extra seconds to run. Every command tried
  the guest agent first and waited out its connection timeout before falling
  back to SSH. Now checked once per VM boot instead of on every command.
- Auto enroll silently enrolling into the wrong Jamf server. It always pushed
  a brand new profile, defaulting to whichever server was first in
  Configuration, ignoring the profile already deployed on the base VM. Now
  reuses an existing profile on the guest's Desktop if one is present.

### Changed

- Activity log now scrolls as a single list and keeps its scroll position
  between refreshes.
- Guest provisioning fields moved into the Create from IPSW form.
- Cleaned up several outdated helper texts in Configuration and the base VM
  prep flow.

## 1.52 — 2026-09-04

### Auto-enrolling VMs at boot (experimental)

- **Added unattended MDM enrollment.** "Auto Enroll VM" (dashboard row menu)
  pushes a fresh enrollment profile to a guest's Desktop and drives System
  Settings through Install → Enroll entirely over SSH/AppleScript — no Screen
  Sharing, no manual clicks. Runs the VM first if it's stopped; refreshes the
  MDM column once it's done, whichever way it goes. Also handles the full
  first-boot Setup Assistant walkthrough when `--random-serial` gives a clone
  a hardware identity macOS treats as never provisioned (not needed on
  macOS 27+, which skips that walkthrough itself).
- **Added "Auto enroll at first boot"** next to Random serial in
  Clone-from-template: a clone made with it checked runs the same flow on its
  own the next time it boots, scheduler-triggered or manual, with no further
  intervention.
- **Added a base-VM prep step** ("Enable Auto-Enrollment Capabilities on Base
  VM", under Prepare base VM for Jamf) that walks a base VM through the two
  one-time TCC grants this automation depends on, with live Autologin /
  Accessibility / enrollment-profile status pills and an on-VM + in-app
  confirmation once both are granted. One-time per base VM — every clone
  inherits the result.

### Dashboard cleanup

- Collapsed Get info, Install Agent, Start Screen Sharing, and Edit Tags into
  a "⋯" menu next to Run/Stop, freeing up width for the SSH and Info columns.
  Added Edit VM and Delete VM shortcuts to the same menu. Install Agent no
  longer waits for a failed check to appear.
- Fixed the menu closing itself a few seconds after opening (it was being
  wiped by the periodic dashboard refresh) and being clipped/requiring a
  scroll for the last couple of rows in the table.
- MDM column now shows the console URL without its `https://` prefix.

### Also

- Removed the redundant per-call SSH override fields from "Deploy MDM
  Enrollment Profile" — it already falls back to the target VM's own
  credentials or the Configuration defaults.
- Moved the Setup Wizard panel to the top of Configuration and removed its
  duplicate button from the header bar.

## 1.51 — 2026-08-27

### VM table cleanup

- **Added a green "OK" / red "KO" label** next to the SSH status dot once a
  guest command has actually been checked, so the result reads clearly
  without squinting at a small dot. The checking (amber, blinking) and
  stopped (grey) dots are unchanged.
- **Removed the separate "SSH"/"agent" pill** next to the status dot in the
  local VM table. Which transport last answered is still available, now as
  the dot's tooltip, instead of a permanent badge crowding the row.
- **Fixed a double-scrollbar glitch in the Info column**: a long unbroken
  token (e.g. an SSH error like `(publickey,password,keyboard-interactive)`)
  could overflow the box horizontally instead of wrapping, showing both a
  horizontal and a vertical scrollbar at once. The box now wraps long tokens
  and only ever scrolls vertically.

### Create / clone VMs: OCI pull moved inline

- **Pulling a base image is now a third option** next to "Clone from template"
  and "Create from IPSW" in Create / clone VMs, styled as one three-button
  group instead of two radio buttons plus a separate, disconnected button.
- **No more popup for this flow**: picking "Pull OCI Image" shows the preset
  chips, registry field, and live pull progress directly in the section: the
  "Pull OCI Image" modal itself is unchanged and still used by the OCI Images
  panel and the first-run empty-state hero card.
- Dropped the decorative down-arrow from this button (the OCI Images panel
  and empty-state hero buttons keep it) and gave the three mode buttons a
  fixed height, so switching between them no longer shifts the row's size.

### Header

- **No more empty pill when the server label is unset.** The label badge now
  hides itself entirely instead of showing as a small blank oval next to the
  host stats.

### Configurable graceful shutdown

- **New toggle in Configuration → SSH & Commands: "Prioritize shutdown using
  SSH".** Off (default) keeps the fast `tart stop` behavior introduced in 1.50.
  On, stopping a VM first asks the guest to shut down cleanly over SSH
  (`sudo shutdown -h now`), waiting up to 30 seconds before falling back to the
  standard stop — a safer option for guests that need time to flush state on
  power-off.

## 1.50 — 2026-08-25

First-time setup is now guided, you can download images without leaving the app, and
the built-in guide has been rewritten.

### Setup wizard

- **A five-step wizard** checks your Mac and Tart installation, confirms where VMs
  will be stored, helps you download a base image, applies settings that match how
  you work, and starts your first VM.
- **A friendlier empty dashboard**: with no local VMs yet, you get a card with
  **Launch Setup Wizard** and **Pull Base Image** instead of an empty table.
- **Three presets**, each a handful of sensible defaults you can change afterwards:
  **DevOps / CI** (headless, no audio, one VM at a time), **Jamf / Mac admin**
  (random serial and MAC, Jamf recon, MDM column on), and **QA tester** (screen and
  audio on).
- **Reopen it any time** from **Setup Wizard** in the header or in **Configuration**.
  Tart Oven remembers that you've finished it once.

### Pull images from the dashboard

- **Pull OCI Image** opens a dialog with one-click choices for macOS 26 (Tahoe),
  macOS 15 (Sequoia), and macOS 14 (Sonoma), plus a field for any other registry
  address.
- **Downloads run in the background** and stream progress into the dialog. Reloading
  the page or closing the dialog doesn't cancel the download or lose the log.
- **Disk space is checked first**: Tart Oven wants at least 25 GiB free before it
  starts, so a large image can't quietly fill your disk.

### Rewritten Helper Guide

- **Eight stages** covering what Tart Oven is for, a five-minute quickstart, working
  with base images, running a fleet, Jamf and MDM, keeping the host healthy, the HTTP
  API, and six troubleshooting runbooks.
- **The Jamf rule spelled out**: clone with a randomized serial and MAC
  (`tart set <vm> --random-serial --random-mac`), or your VMs will overwrite each
  other's inventory records in Jamf.
- **Easier to read**: a table of contents that follows you down the page, a search
  box, and a copy button on every command.

## 1.40 — 2026-08-24

### MDM enrollment column

- **See enrollment at a glance**: a new **MDM** column reports whether each guest is
  enrolled — green with the Jamf Pro URL beneath it when it is, red when the guest
  reports no enrollment, and grey when it hasn't been checked yet.
- **Grey is not red**: a VM that has never been probed, or whose probe failed, shows
  grey. Reporting an unchecked VM as unenrolled was the exact flaw in the line this
  column replaces.
- **The address you'd actually open**: macOS reports the MDM server as
  `https://your-server/mdm/ServerURL`. The column shows `https://your-server`, with
  the raw value on hover.
- **A reliable source**: enrollment comes from a built-in check with a fixed output
  shape, not from the editable Status command, so editing that field can't break the
  column. It runs wherever **Get info** already runs.

### `(no Jamf user)` removed

The default Status command no longer looks up the Jamf username. That lookup printed
`(no Jamf user)` whenever the read failed for *any* reason — including on VMs that
were enrolled and managed perfectly well but had no username profile scoped to them.
It reported healthy VMs as unmanaged, and answered a question the MDM column now
answers properly.

Existing installs are migrated for you: an untouched default Status command is
replaced. One you've customised is left alone.

### Notes

The **Notes** column made way for MDM. Notes themselves are unchanged and still
editable per VM — they just no longer take up a column.

## 1.39 — 2026-08-24

### Guest agent installer fixes

Testing against a VM that genuinely had no agent turned up two bugs in the installer
shipped in 1.38.

- **"Homebrew is not installed" on guests that have it**: a non-interactive SSH
  session starts with a bare `PATH` that doesn't include Homebrew, so the check
  failed on every real guest. The installer now repairs `PATH` before it looks.
- **Incomplete startup files**: the launchd jobs it wrote were missing `PATH`, the
  agent's working directory, and its log paths. `PATH` matters most — commands you
  run through the agent inherit its environment, so anything called by name could
  fail. The generated files now match the official images exactly.

### Documentation

- The **Helper Guide** and README now present the guest agent as the normal way to
  run guest commands, with SSH as the fallback, instead of walking everyone through
  SSH key setup they probably don't need.
- Documented the **Install agent** action, the **Allow SSH fallback** setting, and
  the requirement that the SSH identity file be a full path (or start with `~/`).
- The API reference lists the endpoints added since it was last revised, and no
  longer describes `/api/exec` as SSH-only.
- Fixed the red status-bubble troubleshooting entry, which told you to check SSH
  credentials for something the guest agent now usually handles.

## 1.38 — 2026-08-24

### SSH is now optional

- **Allow SSH fallback for guest commands**: a new setting under **Configuration →
  SSH & Commands**, on by default. Turn it off and Tart Oven talks to guests only
  through the guest agent — if a guest doesn't answer, you get a clear message saying
  so instead of a silent SSH attempt.
- **The SSH setup guide hides itself** when it can't apply. With the fallback off,
  the **SSH setup guide** panel and the **SSH identity file** field disappear.
  Previously the guide sat in VM Management even for fleets where nothing in it
  applied.
- **Deploy MDM Profile is unaffected**: Jamf enrollment copies a file over SFTP,
  which the guest agent can't do, so that path keeps using SSH either way. The
  default SSH username and password stay visible because it still needs them.

### Install the guest agent from the dashboard

- **Install agent**: a running VM whose commands fell back to SSH now offers an
  **Install agent** action. It installs the agent through Homebrew inside the guest,
  sets up its two startup jobs, and then checks that the agent actually answers
  before reporting success — rather than trusting the install output.
- Progress streams to the **Activity** panel. The action needs the guest's SSH
  password and sudo, because the agent is the very thing that's missing and can't
  install itself. It's meant for preparing a base image before you clone it.

## 1.37 — 2026-08-24

### Guest commands run through the guest agent

- **No SSH required**: **Get info** and **Send command** now run through the guest
  agent over a virtual socket — no SSH, no key, no password, no `authorized_keys`,
  no guest networking. Exit codes, output, and `sudo` behave as before. The official
  `ghcr.io/cirruslabs/macos-*-base` images ship the agent preinstalled.
- **SSH still works**: guests without the agent (`vanilla-*` images, for example)
  fall back to SSH exactly as before. Each VM row shows whether **agent** or **ssh**
  answered, so you can see which path is in use.
- **More reliable IP at boot**: VM addresses are resolved with Tart's `agent`
  resolver first — the one Tart documents as working in all cases, needing no guest
  network traffic — before falling back to matching against the host's ARP table.
- **One dead end removed**: the `dhcp` resolver only works for VMs that aren't
  bridged, and Tart Oven always runs bridged, so it could never succeed. It's gone.

### Automatic SSH key provisioning removed

The feature added in 1.36 has been withdrawn. It existed to work around Tart Oven's
own key-only SSH setting, which the guest agent makes unnecessary. It also had two
bugs worth naming: it re-provisioned every running VM roughly every 40 seconds
instead of once, and it skipped `TEMPLATE` VMs — the exact VMs its own setup guide
told you to use.

The **Install the SSH key on new VMs automatically** setting is gone. Tart Oven still
generates an SSH key when one is missing, for the fallback, but never installs it
into a guest on its own.

### Fixes

- **SSH identity file** is no longer labelled "(optional)" — it's required whenever
  the SSH fallback is used. A blank value is repaired from the default on load, and a
  relative path such as `tart-oven` is rejected instead of being quietly resolved
  against the server's working directory (`/`), where it would have written a private
  key.
- **Editing notes no longer clears a VM's SSH username.** Saving notes from the
  dashboard row used to wipe any custom per-VM username, because the editor doesn't
  include that field. A blank submission now means "leave unchanged", matching how
  the password field already worked.
- **Correct pointer in the guide**: the red status indicator pointed at
  Configuration; the SSH setup guide lives in VM Management.

### Suspend fully removed

The Suspend button went away in 1.34, but the endpoint and the suspended states
stayed behind — so a VM suspended by any means became unusable: no Resume, Stop
disabled, and Edit, Rename, and Delete all refusing. All of it is now gone, and any
VM stuck in that state can be stopped and reused normally.

## 1.36 — 2026-08-24

### Automatic SSH key provisioning (opt-in)

> Withdrawn in 1.37. The guest agent made it unnecessary.

- **Hands-off guest access**: a new **Install the SSH key on new VMs automatically**
  setting. When enabled, Tart Oven installs its public key into each running VM about
  a minute after boot, so **Send command** and **Get info** work without running
  `ssh-copy-id` on every VM.
- **Key generation**: if the configured identity file doesn't exist, Tart Oven
  creates one. An existing key is never overwritten.
- **Never repeats itself**: provisioning is skipped when key login already works, so
  a VM that already accepts the key — including clones that inherited it — is left
  alone. A guest that loses the key gets it back on its next boot.
- **Boot-aware retries**: waits 30 seconds for the guest to finish booting, then
  retries with backoff for up to 10 minutes. A guest that rejects the stored
  credentials stops immediately and reports the failure rather than retrying.
- **Safe by default**: ships disabled, honours the scheduler exclude list, skips
  TEMPLATE VMs and OCI images, adds to `authorized_keys` without disturbing keys the
  guest already trusts, and never sends the private key anywhere.

### Header and theme

- **Theme toggle moved to the header.** Light/dark is a per-browser display
  preference, not a server setting, so it no longer lives in Configuration.
- **Memory pressure at a glance**: the header now shows CPU, RAM, and macOS memory
  pressure. VM disk capacity stays on the **Performance** tab, where its chart gives
  it context.
- **Header and charts can no longer disagree.** They now read the same performance
  sample. Each metric falls back independently when its source is unavailable.
- **Fewer redundant fetches**: the Performance tab re-downloads its 24-hour history
  only when there's actually a new sample.

> **API note:** `/api/vms` and the event stream replace the `hostStats` object with
> `performance`, which carries the full sample. The dashboard is the only consumer of
> this field.

## 1.35 — 2026-08-24

### Security

- **Other websites can't drive your dashboard.** Every endpoint that changes
  something now rejects requests that come from another site. This blocks a malicious
  page open in your browser from quietly running guest commands, deleting VMs, or
  rewriting your config. The dashboard itself and non-browser clients such as `curl`
  are unaffected.
- **Safer Tart install and update.** The updater now replaces a directory only when
  it really is a `tart.app` bundle, so a crafted path can't make it delete something
  else.

### VM lifecycle and SSH

- **Rename keeps per-VM state.** Renaming a VM carries its notes, tags, and SSH
  credentials across instead of silently dropping them, so later SSH and MDM
  operations keep working.
- **Long guest commands are no longer cut off.** **Send command** and **Get info** no
  longer treat the SSH *connect* timeout as an overall deadline, so something slow but
  legitimate — `softwareupdate`, say — can run to completion. A genuinely dead
  connection is still dropped quickly.
- **On-demand IP lookup is as robust as boot.** **Get info**, **Send command**, and
  **Deploy MDM Profile** now use the same resolver chain as VM boot, so they work
  after a restart or for VMs started outside Tart Oven — not just right after boot.

### Jamf and MDM

- **A missing Jamf profile fails loudly.** Deploying with a profile that no longer
  exists — a stale dropdown after it was deleted in another tab — now returns a clear
  error instead of quietly enrolling the VM into the old default server.
- **Legacy invitation codes survive a save.** Saving the Jamf profiles list no longer
  drops an older single-server invitation code.

### Dashboard reliability

- **One broken control can't blank the page.** Dashboard event bindings are guarded,
  so a removed or renamed element can no longer throw during startup and take live
  updates, tabs, and buttons down with it.
- **Filters don't commit unsaved settings.** Toggling **Show running only** or
  **Pause** now sends only the field you changed, instead of committing every
  half-edited Settings field along with it.
- **Dead settings removed.** **Shutdown command (SSH)** and **Shutdown wait timeout**
  stopped doing anything in 1.34, so the UI no longer advertises them.
- **Fixed a rare crash** when the dashboard sent an update while a create or clone
  task was still writing its output.

## 1.34 — 2026-08-24

### Multiple Jamf Pro servers

- **Named server profiles**: keep several Jamf environments — Production, Staging,
  Sandbox — in one list, each with its own name, base URL, and masked invitation
  code.
- **Deploy MDM Profile panel**: pick a running base VM, pick the Jamf server,
  optionally override the guest SSH credentials, and push the generated
  `.mobileconfig` to `~/Desktop/mdm_enroll.mobileconfig` in the guest.
- **Partial saves stopped clobbering other settings.** Updating Jamf or SSH settings
  used to reset fields you hadn't submitted and kick the scheduler. Updates now merge
  only what you actually changed and keep existing secrets.

### Fixes

- **VMs failing to get an IP at boot.** On some Macs the address lookup returned
  nothing because of how macOS formats short values in its ARP table, and boot was
  reported as failed. Tart Oven now handles that format and tries several lookup
  methods in turn.

### Dashboard

- **Simpler row actions**: **Run**, **Stop**, **Get info**, **Screen**, and **Edit**.
  Suspend was removed.
- **Fast stop.** Stop now terminates a VM quickly, with a force-kill fallback, which
  suits short-lived test VMs. If your work is data-sensitive, shut the guest down
  from inside first.
- **Changelog in a popup** — read it without leaving the page. Hello.
- **Signed installer package**: `./packaging/build-pkg.sh` signs the binary and the
  installer and writes the result to `~/Downloads`.
- **A more forgiving dashboard**: missing UI elements no longer interrupt the scripts
  that fill in configuration and scheduler controls.

## 1.33 — 2026-08-24

A maintenance release, mostly under the hood.

- **Stalled guests no longer hang the scheduler.** SSH commands now have a real
  deadline based on your configured SSH timeout, so a guest that crashes or drops off
  the network during a boot probe or command can't stall the loops behind it.
- **Safer MDM file transfers**: remote paths are checked, and `../` can't be used to
  climb out of the destination directory.
- **A failure generating an MDM profile now reports an error** instead of taking the
  process down with it.
- **Log rotation handles errors** rather than failing silently.
- **Rapid restarts are safe.** Restarting a VM in quick succession no longer risks
  losing track of the newly started process.
- **Lighter memory measurement.** The periodic memory check no longer briefly pauses
  the rest of Tart Oven while it runs.

## 1.32 — 2026-08-23

### OCI images and local VMs are now separate

- **Two sections on the Dashboard.** **Local VMs** keep every existing action.
  **OCI Images** show the full registry reference, cached size, virtual disk size,
  and when they were last used — and their only action is **Clone**.
- **Clone knows what you clicked.** Cloning an OCI row opens VM Management in clone
  mode with the exact tag or digest already selected.
- **Search covers both sections.** **Show running only** hides OCI images and shows
  only active local VMs.
- **Local-only actions stay local.** Edit, delete, and Jamf preparation exclude OCI
  entries. The clone-source picker offers both.

### Scheduler

- **OCI images are excluded from scheduling** by default, including on existing
  installs that predate the setting. You can turn that off if you want them back in
  rotation, and the choice survives restarts.
- Per-VM and per-template exclusions work as before.

A note on provenance: Tart reports a clone as a local VM and doesn't say which OCI
image it came from, so neither does Tart Oven.

### API

- `/api/vms` now includes `source`, `disk`, `size`, and `accessed` for entries
  discovered through Tart.

## 1.31 — 2026-08-23

### Memory-pressure safeguards

- **New VMs wait when the host is under critical memory pressure.** This covers both
  scheduled and manual starts. Running VMs are left alone, and the gate clears as soon
  as pressure drops back to warning or normal.
- **A missed reading doesn't unlock the gate.** If a pressure sample can't be taken,
  the last known state stands.
- **The Performance card tells you** when starts are being deferred.
- **No `purge`.** Tart Oven never runs macOS's `purge` command — memory held by
  running VMs is not a stale file cache, and treating it as one doesn't help.
- **The VM editor suggests lowering memory** in small, tested steps when host
  pressure warrants it. Tart Oven never changes VM memory for you; changes apply on
  the next boot.

### Recovery controls

> Suspend was removed again in 1.34 and fully cleaned up in 1.37.

- Added per-VM **Suspend** and **Graceful shutdown** actions.
- **Graceful shutdown** sends the configured shutdown command, waits for the guest to
  stop, and leaves it running with a visible error if it can't confirm. It never kills
  the VM behind your back.
- **Stop is unchanged**, including its fallbacks.
- Suspended VMs are protected from configuration, rename, and delete until they're
  resumed and stopped normally.

## 1.30 — 2026-08-22

### Host performance monitoring

- **A new Performance tab** with current values and charts for host CPU, physical
  memory in use, macOS memory pressure, system disk capacity, Tart VM storage
  capacity, disk read/write throughput, uptime, and the time of the latest sample.
- **Samples every 60 seconds**, starting at launch. History holds up to 24 hours and
  resets when Tart Oven restarts — performance data isn't saved to disk.
- **Real CPU utilization** replaces the old load-average display.
- **No extra moving parts.** Metrics are collected in-process; there's no external
  service, agent, or dashboard asset to install.
- **Unavailable metrics say so** and don't hide the ones that did collect. The green,
  amber, and red colours are informational — they never trigger alerts or act on your
  VMs.
- Added `GET /api/performance`.

## 1.29 — 2026-08-21

### Prepare a base VM for Jamf

- **VM Management → Prepare base VM for Jamf** generates an enrollment profile from
  your saved Jamf Pro base URL and invitation ID and copies it to the guest's Desktop
  as `mdm_enroll.mobileconfig`.
- **The target picker shows running VMs only**, and the panel explains the intended
  workflow: prepare one running base image, stop it, and clone it — so each new VM
  gets the file without inheriting an already-enrolled identity.
- **Global SSH credentials** default to `admin` / `admin`. Per-VM credentials win
  where they're set.
- **The transfer is verified.** Tart Oven reads the file back from the guest and
  confirms it's byte-for-byte identical before reporting success, and each stage —
  configuration, VM selection, IP lookup, SSH authentication, upload, verification —
  reports its own clear failure.
- **No external `ssh` or `scp`.** The transfer uses a built-in SSH/SFTP client, so
  behaviour doesn't depend on what's installed on your Mac.
- **Duplicate requests are blocked** while a copy is already running.
- Added `POST /api/vm/mdm-profile`.

What Tart Oven does *not* do: install the profile inside the guest, stop the prepared
base VM, or create the clones. Those stay your call. The guest must be running,
reachable, and have Remote Login enabled before the copy.

### Secrets

- **Invitation IDs and SSH passwords are write-only** in API responses. The dashboard
  is told that a value exists, never what it is.
- **Blank means unchanged.** Submitting an empty password or invitation code keeps
  the saved one instead of erasing it.
- Values live in `~/.tart-oven/state.json`, written owner-only. They're meant for
  short-lived VM workflows, and they're kept out of logs and error messages.
- **Jamf base URLs are validated** as real HTTP or HTTPS addresses.

### VM boot reliability

- **Fixed: bridged VMs stopped seconds after starting** with
  `boot failure: no IP after 60s`, even though the VM had started correctly.

  The cause was on the host: when Tart ran underneath Tart Oven's background agent,
  its address-lookup subprocess came back empty, and Tart treated that as final even
  when asked to wait. Tart Oven read that as a full boot timeout and killed a
  perfectly healthy VM.

  Tart Oven now owns the boot deadline itself, reads the host's routing table
  directly, and matches the VM's MAC address against it. It keeps retrying until an
  address appears or your configured boot timeout expires.
- **VM names used for file lookups** are restricted to a single safe path component,
  with `..` explicitly rejected.
