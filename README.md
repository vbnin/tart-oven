# Tart Oven

Tart Oven is a local web console for managing [Tart](https://github.com/openai/tart) virtual machines on an Apple Silicon Mac. It can pull VM images, create runnable clones, start and stop guests, run commands, rotate VMs on a schedule, and show host and MDM status.

Tart Oven runs on macOS and manages macOS virtual machines.

Current release: **2.5.0** · [Changelog](CHANGELOG.md)

<p align="center">
  <img src="assets/screenshots/dashboard.png" alt="The Tart Oven dashboard: local VMs with their state, access, internet and MDM status, one of them enrolling" width="900">
</p>

## Prerequisites

You need:

- An Apple Silicon Mac.
- macOS 26 Tahoe or later. The installer package refuses to install on earlier versions.
- An administrator account for package installation.
- An active Wi-Fi or Ethernet connection with DHCP. Tart Oven uses bridged networking for its guests.
- At least 25 GiB free in the VM storage location. Allow more space for images and local clones.

Tart does not need to be installed first. Tart Oven can install it during setup.

Tart Oven limits the host to two running VMs at a time. Apple's macOS license also places conditions on virtualized macOS use; review the license that applies to your host and guest version.

## Quick start

### 1. Install Tart Oven

Download `TartOven-2.5.0.pkg` from the [release page](https://github.com/vbnin/tart-oven/releases).

Open the package in Finder or install it from Terminal:

```sh
cd "$HOME/Downloads"
sudo installer -pkg "./TartOven-2.5.0.pkg" -target /
```

The package installs:

- `/Library/Application Support/Tart Oven/tart-oven`
- `/Library/LaunchAgents/com.tartoven.agent.plist`
- `/Applications/Tart Oven.app`, a shortcut that starts Tart Oven if it is stopped and opens the dashboard (see [Starting and stopping Tart Oven](#starting-and-stopping-tart-oven))
- `/usr/local/bin/tart-oven`, a link to the binary (see [Starting and stopping Tart Oven](#starting-and-stopping-tart-oven))
- The Tart guest agent installer, which Tart Oven copies into the shared folder of every guest

It starts Tart Oven for the logged-in user and normally opens the dashboard. If the browser does not open, run:

```sh
open http://127.0.0.1:9000
```

If you turned on HTTPS, use `https://` instead (see [Security](#security)).

### 2. Install Tart

If the dashboard says Tart is missing, click **Install Tart**. You can also open **Configuration → Setup Wizard** and click **Install Tart CLI**.

Wait for the installation task to finish before continuing.

### 3. Pull a base image

1. On **Dashboard**, click **Pull OCI Image**.
2. Choose a curated image, such as **macOS 15 (Sequoia)**.
3. Click **Pull Image**.
4. Open **Logs** and wait for the pull task under **Activity** to finish.

A cached OCI image is a source for cloning. It is not the local VM you will run.

### 4. Create a local VM

1. Return to **Dashboard**.
2. Under **OCI Images**, click **Clone** beside the image you pulled.
3. In the **Create / clone VMs** window that opens, enter a **Name template**, such as `sequoia-$AUTONUM`.
4. Leave **How many to create** set to `1`.
5. Review **CPU cores**, **Memory (MB)**, and **Disk size (GB)**.
6. Keep **Random MAC** and **Random serial** selected.
7. Click **Create VMs**.
8. Wait for the clone task under **Logs → Activity** to finish.

The template is the VM's name, and may use two variables (click the **?** beside the field):

- `$RAND8` becomes 8 random capital characters (0-9, A-F), such as `12AB34CD`. A blank template is just `$RAND8`.
- `$AUTONUM` becomes the next free number: `sequoia-$AUTONUM` gives `sequoia-1`, `sequoia-2`, and so on. Numbers already in use are skipped.

If a VM with the same name already exists, `-1`, `-2`, and so on is added (`lab` becomes `lab-1`). Names can't contain `/`, `:` or `\`, or start with `-` or `.`.

### 5. Run it

1. Open **Dashboard**.
2. Find the new VM under **Local VMs** and click **Run**.
3. Wait until its state is **running** and an IP address appears.
4. Click **Refresh info**.

A successful result shows the guest hostname, serial number, and macOS version. That is your first working Tart Oven VM.

For the curated Cirrus Labs macOS images, you can also click **Screen**. Their default login is:

- Username: `admin`
- Password: `admin`

## Basic usage

### The dashboard at a glance

The tabs along the top are:

- **Dashboard:** your **Local VMs** and the cached **OCI Images**.
- **Performance:** host CPU, memory, memory pressure and disk use, with up to 24 hours of one-minute samples.
- **VM Management:** create, clone and pull VMs (with their progress), prepare a base VM for Jamf, and the bundled Tart guest agent.
- **Configuration:** scheduler, Tart, SSH and server settings, and the Setup Wizard.
- **Logs:** Tart logs, **Activity** (pulls and clones in progress) and run history.
- **Helper Guide:** this document.

On the Dashboard:

- **+ Create VM** opens the **Create / clone VMs** window without leaving the Dashboard. It is the same form as under **VM Management → Create / clone VMs**, which stays there too; once you click **Create VMs** the window closes and the progress, **Show logs** and **Cancel** appear under **VM Management**. **Scheduler** and **Refresh** sit beside it, and **Show All / Show Running** filters the list. **Refresh** also runs **Refresh info** on every running VM.
- Click a column name, or its arrows, to sort the **Local VMs** and **OCI Images** tables. The choice is remembered.
- In **Local VMs**, **Name** and the action buttons stay in place while the columns between them scroll sideways. A shadow on the left or right edge means there are more columns that way. Drag the line at the right edge of a column title to resize it, or focus it and press the arrow keys. Double-click the line to reset that column. Widths are remembered in this browser.
- The **Snapshots** column counts each VM's [snapshots](#snapshots-and-suspend). Click the number to open them.
- The **Access** column shows whether commands can reach the guest: **Agent** (the Tart guest agent answers) or **SSH** (the fallback). When the agent works, only it is shown. A stopped VM keeps its last known status, faded.
- The **Internet** column shows whether the guest can reach the internet, in the same style as **Access**: green **OK**, red **KO**, grey when it has not been checked. Hover a red **KO** for the reason. Tart Oven asks the guest to fetch Apple's captive-portal page, so a Wi-Fi sign-in page or filtering proxy counts as offline. A stopped VM keeps its last result, faded.
- Access, Internet, MDM and Info are checked after boot, by **Refresh info**, and automatically for every running VM at the **VM info refresh interval (s)** set in **Configuration → Tart Settings** (120 s by default, 0 turns it off, 86400 at most).
- The **ⓘ** button opens **VM details**: state, IP, last start and stop, uptime, hardware, Access, Internet, MDM enrollment, the last **Refresh info** output, tags and notes. It updates live.
- Click a **?** beside a setting for its help text. Click a section title to collapse it; Tart Oven remembers which are open. The switch in the header toggles dark and light mode.
- Leaving **Configuration** with unsaved changes asks whether to save, discard or keep editing.

The **Setup Wizard** (Configuration) opens by itself on a first run with no VMs, and you can relaunch it any time. It has five steps:

1. **Environment** checks that the Mac has an Apple silicon chip, and that Tart is installed and up to date. It can install or update Tart for you, and shows a green check once Tart is in place. Below that, **Extra features** turns on the optional Jamf and agentic AI sections of the dashboard; both are off by default, and you can change them later under **Add-Ons**.
2. **Storage & Server** shows the VM storage path, which you can change, and the free space there. Tart Oven recommends 40 GB or more, and warns if there is less, but you can continue. It also shows the server address.
3. **First VM** offers two routes. **Pull an OCI image** is the quickest: it downloads a prepared macOS image you can clone. **Build a fresh VM from an IPSW** starts from Apple's restore image for a clean install, in the macOS version you choose. Pick one, then pull the image or choose a version from the list; versions already downloaded are marked in green. To use a restore image you already have, type its path under **Or a file on this Mac** or click **Browse…** (the Finder window opens on the Mac running Tart Oven; from another computer, type the path). A file works even while the online list is still loading. You can also skip this step.
4. **Purpose** sets starting defaults. **Testing / Troubleshooting** keeps the scheduler off and runs VMs with a full display and audio. **Demo / Data Generation** turns the scheduler on and runs scheduled VMs headless with audio off. Change any of it later in Configuration.
5. **Review** summarises your choices, including the extra features.

### Updates

Tart Oven checks GitHub for new Tart and Tart Oven releases at startup and every 24 hours. A banner in the top right links to **Update Tart** or to the Tart Oven release page. Closing a banner hides it until a newer version appears or Tart Oven restarts. Turn each check off with **Check for Tart updates** (Tart Settings) and **Check for Tart Oven updates** (Server Settings).

### Images and VMs

Tart Oven keeps two kinds of entries separate:

- **OCI Images** are cached registry images used as clone sources.
- **Local VMs** are runnable, editable copies.

Pull an image once, then create local clones as needed. You can start a pull from **Dashboard → OCI Images**, or from the **Create / clone VMs** window (**+ Create VM**, or **VM Management → + New VM**) by picking **Pull OCI Image** alongside **Clone from template** and **Create from IPSW**.

### Starting and stopping Tart Oven

If Tart Oven is stopped and you would rather not use Terminal, open **Tart Oven** from Applications (or Spotlight). It starts the server if needed, waits until it answers, and then opens the dashboard in your default browser. It uses the address and HTTP or HTTPS setting from Tart Oven's saved settings, shows no window of its own, and only displays an alert if the server cannot be started. If the dashboard is already running, it just opens it.

The package also installs a `tart-oven` command in `/usr/local/bin`. From Terminal:

```sh
tart-oven open      # start if needed, then open the dashboard
tart-oven start     # start the server in the background
tart-oven stop      # stop it (same as Stop server in the UI)
tart-oven restart
tart-oven status    # running or not, version and URL
tart-oven token generate   # create or rotate the dashboard access token
tart-oven token revoke     # remove the token
sudo tart-oven uninstall   # remove Tart Oven from this Mac (see Uninstall Tart Oven)
```

`tart-oven` with no command runs the server in the foreground, which is what the LaunchAgent does. If **Launch at login** is off, `start` runs the server without launchd until you stop it or log out.

### VM actions

The Dashboard provides three buttons next to each VM: **Play** (blue), **Pause** (orange) and **Stop** (red), plus a "⋯" menu with the rest. Hover a button for what it will do; a greyed-out button can't act right now.

- **Play** starts a stopped VM, or resumes a suspended one where it left off.
- **Pause** suspends a running VM: it saves the VM's memory and stops it, and **Play** brings it back in seconds. It is greyed out for a VM that was not started suspendable (see [Snapshots and suspend](#snapshots-and-suspend)).
- **Run with arguments** (⋯ menu) opens a window to choose `tart run` options for one run: display (headless, Screen Sharing, or Virtualization VNC, which works before login and in recovery), network (shared NAT, host only, Softnet) and options such as no audio or boot into recovery. The choice replaces **Custom run arguments** for that run, and **Restart VM** keeps it. It opens pre-filled with what a normal run would use. **Suspendable** follows the VM's **Start suspendable** setting and stays on while that setting is on. Suspendable turns audio off, so **No audio** is forced on and greyed out while Suspendable is on.
- **Restart VM** (⋯ menu) restarts a running VM, keeping the options chosen in **Run with arguments**.
- **Stop** shuts the VM down. On a paused (suspended) VM it discards the saved memory, so the VM quits fully. On a running VM it asks Tart to stop it with a short timeout and may force termination. Enable **Prioritize clean shutdown** in **Configuration → SSH & Commands** to instead ask the guest to shut down cleanly (via the guest agent or SSH) first (up to 30 seconds) before falling back to the fast stop. It is safer for guests that need time to flush state on power-off.
- **VM Snapshots** (⋯ menu) opens the VM's snapshots.
- **Refresh info** (⋯ menu) re-checks the VM's IP, its Agent and SSH status, its internet access and its MDM enrollment, then runs the configured status command inside the guest to collect its info again. Changing a running VM's hostname runs it automatically.
- **Install Agent** (⋯ menu) installs the bundled Tart guest agent package into a running guest over SSH, so it no longer needs SSH fallback for commands.
- **Start Screen Sharing** (⋯ menu) opens macOS Screen Sharing when the guest has an IP and Screen Sharing is enabled.
- **Edit VM** (⋯ menu) opens a window with the VM's hardware (CPU, memory, disk, display), **Rename to** (accepts the same `$RAND8` and `$AUTONUM` variables as a name template), new random MAC and serial, hostname, **Start suspendable**, SSH credentials (tick **Remove** beside a custom user or password to go back to the defaults), enrollment, and tags and notes. Tags already used on other VMs appear under **In use:** to click; typing a tag in any capitalisation uses the spelling already in use, so `macos26` never sits beside `macOS26`. While the VM runs, only tags, notes, SSH credentials and auto-enroll can change; stop it for the rest.
- **Hostname** (Edit VM, or Create / clone VMs) sets the guest's computer name, local hostname and hostname with `scutil`, either to a custom name or **Same as VM name**. It's applied while the VM is running, or at its next boot, and needs the guest agent or SSH plus the guest's sudo password. Characters other than letters, digits and hyphens become hyphens in the network names.
- **Auto enroll at next boot** (Edit VM → Enrollment) — see [Auto-enrolling VMs at boot](#auto-enrolling-vms-at-boot-experimental) below.
- **Delete VM** (⋯ menu) permanently deletes that VM, after a confirmation prompt. A VM with snapshots asks whether to delete them too, or to use one of them as the VM.
- **Delete several VMs at once:** click a VM row to select it, **Command**-click to add or remove rows, and **Shift**-click to select the rows between the last clicked row and this one. A red trash icon appears left of **+ Create VM**; it asks once, then deletes the selected stopped VMs and their snapshots. Running VMs are skipped.

Tart Oven only manages macOS guests; Linux VMs are not supported.

Official `ghcr.io/cirruslabs/macos-*-base` images include the Tart guest agent. Guest commands can then use `tart exec` without SSH credentials or guest networking.

Those images start the agent only once someone logs in. The agent package that Tart Oven installs (**⋯ → Install Agent**) starts it at boot instead, so commands also work while nobody is logged in, such as on a freshly started VM sitting at the login window. A VM's details window shows **Agent starts: At boot** or **At login**. To switch an existing VM, run **Install Agent** on it once (it needs SSH or a logged-in session the first time), then clone from it.

For a custom guest without the agent, use **⋯ → Install Agent** (requires SSH), or manually install it from the VM's shared folder (Finder → My Shared Files → host_resources → tart-guest-agent → double-click the .pkg; **VM Management → Tart guest agent** also has a **Download PKG** button). Install it once on a base VM before cloning.

### Snapshots and suspend

A **snapshot** is a full copy of a VM, taken on demand, to go back to or to try something risky. Open **⋯ → VM Snapshots** (or click the number in the **Snapshots** column) to create, run, restore and delete them.

- **Create snapshot** copies the VM, with a **comment** for why you took it (edit it later in the list). The VM can be running or stopped. Copies are instant and take almost no space until the VM and the snapshot drift apart.
- A snapshot keeps the VM's serial number and MAC address, so a VM and its snapshots **never run at the same time**: Tart Oven refuses to start one while another runs. Snapshots of different VMs are independent.
- Snapshots are not listed as VMs, and the scheduler never starts them. Run one from the snapshot list when you want to look inside.
- **Restore** replaces the VM with that snapshot: the snapshot becomes the VM, with its name and settings (tags, notes, credentials), and the VM's current state is discarded. Take a new snapshot first to keep it. Both must be stopped.
- **Delete** removes a snapshot. Deleting or renaming a VM takes its snapshots into account: renaming renames them too, and deleting asks whether to delete them as well or to use one as the VM.

**Pause** suspends a VM: it saves the running VM's memory to disk and stops it. **Play** on a suspended VM resumes exactly where it left off, in a few seconds, without booting. **Stop** on a suspended VM discards the saved memory.

It only works for a VM started suspendable. Each VM has its own **Start suspendable** setting, off for new VMs: turn it on in **Edit VM**, or when creating or cloning in **Create / clone VMs**. **Run with arguments → Suspendable** does it for one run. The scheduler's **Suspend mode** overrides the VM's setting for the scheduler's own starts (see [Scheduler](#scheduler)). Suspendable VMs have no audio or entropy device (a Tart limitation), so leave it off for a VM that needs sound. A VM started without it can't be suspended: Tart saves a state that can never be restored, so Tart Oven greys out **Pause** for it.

Snapshots and suspend work together. A snapshot of a suspended VM keeps its memory (tagged **memory**): running it resumes at the moment the snapshot was taken. For a running suspendable VM, switch on **Include memory** when creating the snapshot: the VM pauses for a few seconds while it is copied, then resumes.

### Guest commands

Each VM on the Dashboard has a **`>_`** button next to its **Stop** button (the red square). Click it to open that VM's terminal window.

1. Type a command at the prompt at the bottom, such as `sw_vers`. Enter runs it; Shift+Enter adds a line for a multi-line command. Up and Down bring back earlier commands.
2. If the command uses `sudo`, Tart Oven supplies the password: the one you type in the **Custom sudo password** field, otherwise the VM's own custom SSH password if it has one (**Edit VM**), otherwise the default one (**Configuration → SSH & Commands**). With no password available, `sudo` fails at once instead of waiting.
3. The output appears above, like a terminal. **Stop** ends a running command, in the VM as well. **Clear** empties the window.

The line under the title says **Sending commands as:** and names the guest account (a **VM setting**, or the **default**), with **Change** to open Edit VM. The window checks which account the guest really runs commands as, and warns if that differs: when the account doesn't exist, the guest agent quietly runs commands as `root`.

To run a whole script, click **Run script…** and pick a `.sh` file in Finder, or drop one on the window. You see its name, size and first lines first, and nothing runs until you click **Run script**. A script that starts with `#!` runs under that interpreter; any other runs in bash. Scripts up to 200 KB work, and `sudo` inside them gets its password the same way. **Stop** ends the script and everything it started in the VM.

Commands run as the VM's SSH user (`admin` unless you changed it under **Edit VM**), whether or not that user is logged in. When they are, commands run inside their desktop session, so scripts that drive apps still work; with nobody logged in there is no desktop session to drive. The window shows live guest agent and SSH status at the top, and each VM remembers its own console output, command history, draft and sudo password across open/close cycles.

Shortcut buttons above the prompt let you run common Jamf commands in one click: `jamf manage`, `jamf recon`, `jamf policy`, and `jamf checkJSSConnection`. They appear when **Configuration → Add-Ons → Display Jamf-related features** is on.

### Running a built app in a VM

`tart-oven run-app` copies a built Mac app into a running VM and starts it there, then prints the first few seconds of the app's output. It does not attach a debugger.

```
tart-oven run-app "HelloVM" "/path/to/HelloVM.app"
```

- The VM must be running, and its user must be logged in at the console, because the app opens its window in that session.
- The app is copied into the **VM shared directory** (set in Configuration, and seen in the guest as `host_resources`) under `vm-apps/<VM>/`, and started from there. Running it again replaces the copy and stops the previous run.
- The app's output goes to a log in the VM at `/private/tmp/tart-oven-run/<App>/run.log`.

To run an Xcode build in a VM, see [Use Tart Oven for app debugging in Xcode](#use-tart-oven-for-app-debugging-in-xcode).

### Crash reports from a VM

`tart-oven crash-reports` lists the crash reports a VM has written, newest first. Add an app name to see only that app's reports. `tart-oven crash-report` prints one of them.

```
tart-oven crash-reports "HelloVM" HelloTart
tart-oven crash-report "HelloVM" HelloTart-2026-11-22-121542.ips
```

Reports are read from `~/Library/Logs/DiagnosticReports` in the VM, as the VM's user. The VM must be running. Nothing in the VM is changed.

### Use Tart Oven for app debugging in Xcode

Tart Oven can run the app you are building in an Xcode project inside a VM. Press **Command-B** (Build), and the app is copied into the VM and starts there, while Xcode stays on your Mac. This is useful for checking how an app behaves on a clean macOS guest. There is no debugger: breakpoints and stepping are not available. The app's printed output and any crash reports are the debugging tools.

**Before you start**

1. Install Tart Oven 2.4.0 or later.
2. Start a macOS VM in Tart Oven. Someone must be logged in at the VM's console, and the Tart guest agent must be installed (**⋯ → Install Agent**).
3. Note the VM's name, as shown in the list.

**Add the post-action**

1. In Xcode, choose **Product → Scheme → Edit Scheme…**.
2. Select **Build** in the left column, then **Post-actions**.
3. Click **+**, choose **New Run Script Action**, and set **Provide build settings from** to your app target.
4. Paste this script, and replace `YOUR-VM-NAME` with the VM's name:

```
exec "/Library/Application Support/Tart Oven/tart-oven" run-app "YOUR-VM-NAME" "$BUILT_PRODUCTS_DIR/$FULL_PRODUCT_NAME"
```

5. Click **Close**.

**Use it**

- **Command-B (Build)** builds the app, copies it into the VM, and starts it there. Xcode reports the build as successful once the app has started.
- **Command-R (Run)** also starts a copy on your Mac, because Xcode's Run action always does that. Use Command-B when you want the app only in the VM.
- If the VM is not running, nobody is logged in there, or the Tart Oven server is not running, the build fails and Xcode shows the Tart Oven message.

**After a crash**

Use `tart-oven crash-reports` and `tart-oven crash-report` (see above) to read the crash report for the app that crashed in the VM.

## Configuration

Open **Configuration** to change Tart Oven settings. Click **Save configuration** to apply them: while there are unsaved changes, it stays at the bottom of the window with an **Unsaved changes** note. Each section lists its text fields first and its switches together below them. A switch that turns some fields on sits right above them, and those fields are greyed out while it is off. Settings you rarely change sit under **Advanced** in their section.

Important defaults include:

- **VM storage path:** `/Users/Shared/Tart` (Tart's `TART_HOME`)
- **VM shared directory:** `/Users/Shared/Tart/Resources` (appears in each guest as `host_resources`)
- **Tart binary path:** `/Applications/tart.app/Contents/MacOS/tart`
- **Listen:** `127.0.0.1:9000`
- **Scheduler:** paused
- **Maximum concurrent VMs:** `1`, configurable up to `2`
- **OCI images excluded from scheduling:** enabled

Restart Tart Oven after changing **Listen**.

If another program already uses the **Listen** port when Tart Oven starts (port 9000 on a fresh install), Tart Oven uses the next free port, up to 50 above it, and saves that address in the configuration. `tart-oven open`, `status` and the other commands read the saved address, so they find it. A port you give with `-listen` is never changed, and a Tart Oven that is already running on a port is never moved.

### Scheduler

The scheduler can rotate stopped local VMs in sequential or random order.

You can configure:

- How often it acts.
- How long each VM runs.
- Maximum concurrent VMs.
- Daily active hours.
- VMs that should never be selected.
- Headless mode.
- Whether VMs are suspended instead of shut down.

The scheduler is off until you start it. When running, it stops VMs whose configured run window expires. Outside configured daily hours, it can stop all running VMs, including VMs started manually.

With **Suspend mode** on, the scheduler starts every VM it picks suspendable, whatever that VM's own **Start suspendable** setting says, and suspends it instead of stopping it when its run window ends or the daily hours are over. Later runs resume suspended VMs as if they were stopped ones, in seconds instead of a full boot. A running VM that was not started suspendable is stopped as before, since its state could never be restored, and so is a VM whose suspend fails. With the setting off, the scheduler leaves suspended VMs alone, so VMs it suspended earlier stay suspended until you resume or stop them yourself.

Keep **Exclude OCI images from scheduler** enabled so registry cache entries remain clone sources.

### Creating a VM from an IPSW

**VM Management → Create from IPSW** builds a new macOS VM from a restore image. Pick a version from the **macOS version** list, which Tart Oven loads from [AppleDB](https://github.com/littlebyteorg/appledb) and refreshes daily, or click **Browse…** to choose a local `.ipsw` in a Finder window (only available in a browser on the Mac running Tart Oven). You can also type or paste a path or an `http(s)://` URL into **IPSW path or URL**; the old `latest` shortcut is gone. Versions that Tart has already downloaded (they are kept in `cache/IPSWs` inside your VM storage path) are marked **✓ Downloaded** in green, and picking one uses that copy instead of downloading it again. Tick **Include betas** to list pre-release builds. Only builds Apple still signs for virtual Macs are listed; your Mac must be able to run the macOS version you pick.

### Guest provisioning (macOS 27+)

**VM Management → Create from IPSW** has a "Guest provisioning" section that can seed a fresh guest's account (full name, username, password, auto-login, remote login) automatically, using Tart's `--provisioning-opts`. It only applies to that specific new VM's creation — the options are entered per create, not saved, and are consumed on the guest's very first boot, so cloning or pulling an OCI image always skips it. This needs both the Tart Oven host and the new guest running macOS 27 or later, plus a tart build that supports `--provisioning-opts`; the section is greyed out with an explanatory hint until both are detected. Leave it off (the default) if you don't need it.

## Jamf and MDM

Tart Oven can enroll the VMs you clone in Jamf Pro or Jamf School on their first boot, with no profile on the base VM. Turn on **Configuration → Add-Ons → Display Jamf-related features** (off by default), then open **VM Management → Prepare VM for Jamf**. It has two numbered steps, and auto enroll needs both:

1. **Jamf Server Profiles.** Click **+ Add Jamf Server**, choose **Jamf Pro** or **Jamf School**, and enter the server name and base URL, then the invitation ID (Pro) or the network and location IDs (School). In the form, the button next to the type selector explains the values. For Jamf Pro, **How to get an enrollment invitation ID** gives a Terminal recipe that creates a reusable invitation through the API, which needs no email (SMTP) setup in Jamf Pro. For Jamf School, **How to find enrollment information** says where the network and location IDs are (Devices, then Enroll Devices).
2. **Enable Auto-Enrollment Capabilities on Base VM.** Run this script once on the base VM, before you clone it (see [Preparing the base VM](#preparing-the-base-vm)). This is the step people miss: without it, auto enroll fails on every clone.

Then clone the base VM with **Random MAC** and **Random serial** on, and choose a server under **Auto enroll at first boot**. Each clone gets its own profile from that server at its first boot and enrolls itself (see [Auto-enrolling VMs at boot](#auto-enrolling-vms-at-boot-experimental)).

Do not put an enrollment profile on the base VM, and do not enroll it. A Jamf Pro profile there is simply not needed. A Jamf School profile there would be worse: it contains a client certificate and its password, so every clone would present the same device identity, and the devices would collide in Jamf School. Tart Oven refuses to reuse such a profile on a clone and asks you to choose a server instead.

### Copying a profile manually (optional)

**Copy a Profile Manually**, below the two steps, puts a profile on one running VM's Desktop (`~/Desktop/mdm_enroll.mobileconfig`) so you can install it yourself. Choose the VM and the server, then click **Copy profile to Desktop**. It goes through the guest agent, or over SFTP with the VM's own SSH user and password if set, otherwise the defaults from Configuration. You don't need it for auto enroll.

### Jamf School

Jamf School creates a new profile, with a new client certificate, every time one is downloaded. Tart Oven downloads a fresh one for every copy and every auto enroll and never stores it, so each one adds an enrollment credential in your Jamf School tenant, whether or not that VM ever enrolls. The server address must start with `https://`, and the profile is sent to the guest without appearing in any command line on the Mac. The download replays the steps of Jamf School's own enrollment web page, so a change to that page can break it; the error says which of its three steps failed.

### The MDM column

The **MDM** column is updated when Tart Oven probes a guest:

- Grey means it has not been checked.
- Red means no enrollment was reported.
- Green shows an enrolled server.
- Orange, pulsing, with the word **Enrolling**, means an enrollment is running on that VM now. It goes back to the result of the check when the enrollment ends.

Jamf invitation values, Jamf School network and location IDs, and guest SSH passwords are stored locally in `~/.tart-oven/state.json`. The file is owner-only, but the values are not encrypted.

## Auto-enrolling VMs at boot (experimental)

Tart Oven can drive System Settings inside a clone itself, through the guest agent or SSH: it pushes the profile, clicks through Install and Enroll, and types the password, so a batch of freshly cloned VMs enroll themselves.

### Preparing the base VM

**VM Management → Prepare VM for Jamf → 2 Enable Auto-Enrollment Capabilities on Base VM** runs a script once on the base VM. It grants the two permissions the enrollment script needs (Automation and Accessibility). They live on the base VM's disk, so every clone made from it afterward inherits them: run it once per base VM, not per clone, and again only if you rebuild the base VM.

Before you run it (**1. Prerequisites** in the step lists this too):

1. Create a clean base VM from an IPSW file or OCI source, and complete Setup Assistant.
2. Make sure FileVault is off, and turn on autologin for the main user (**System Settings → Users & Groups → Login Options**; the option needs FileVault off).
3. Install the Tart guest agent, or set up key-based SSH access.
4. Set the VM's language to English, in any region (US, UK, Australia...). The enrollment script finds buttons by their English names, so another language makes it fail.

Then:

1. Start the base VM and keep Screen Sharing open to it.
2. Select it under **Target Running VM**, click **2. Check compatibility** if you want to see where it stands, then **3. Run accessibility script**.
3. On macOS 27.2 and earlier, click **Allow** on the Automation prompt, and turn on "sshd-keygen-wrapper" (over SSH) or the Tart guest agent (when the VM has it) in the Accessibility settings the script opens for you. On macOS 27.3 and later, follow the popups the script shows on the VM (see the next section).
4. Wait for the confirmation dialog on the VM's screen, or the banner in Tart Oven, once the permissions are confirmed. Then stop the base VM.

**2. Check compatibility** shows a VM's current Autologin, Accessibility and Language status at any time (Language is green for any English variant, with the code the VM reports, such as `en-GB`). A check reports Unknown rather than guessing when it can't complete; that is not the same as "not compatible."

#### macOS 27.3 and later

macOS 27.3 replaces the Accessibility permission this script used, and System Settings no longer lets scripts see its Device Management pane. On a 27.3 base VM the same **Run script** button sets up a different path, driven by VoiceOver (Apple's screen reader, controlled with AppleScript from inside the VM). It needs three one-time steps, and each one shows a popup on the VM that says what to click:

1. In VoiceOver Utility, tick **Allow VoiceOver to be controlled with AppleScript** and enter the admin password.
2. Wait for **Welcome to VoiceOver**. It can take up to 30 seconds to appear. Tick **Do not show this message again**, click **Use VoiceOver**, then click **Done** in the popup. If the welcome window never shows, it was dismissed on an earlier run; just click **Done**.
3. Click **Allow** when the VM asks to let the process control VoiceOver. The popup for this step appears once the prompt is due.

When the helper script finishes, it also installs a small login helper (`/Library/LaunchAgents/com.tartoven.voiceover-off.plist`) that closes VoiceOver a few seconds after each login on the base VM and on the VMs cloned from it. Auto Enroll starts VoiceOver itself when it needs it. To add the helper to a base VM prepared earlier, run the helper script on it again. The dashboard shows an **MDM Ready** tag on the VM where the script finished, and an **Auto Enroll** tag while the flag is on. Both tags need **Display Jamf-related features** turned on.

### Enrolling automatically

With a prepared base VM:

- **Auto enroll at first boot**, in **Clone from template**, lists your Jamf server profiles (Pro or School; see [Jamf School](#jamf-school) for what a School profile costs). Choose one and each clone is flagged so its very next boot, by the scheduler or by hand, runs the enrollment script on its own: push that server's profile, click through Install and Enroll, then refresh the MDM column. Leave it on **None** to skip.
- **Auto enroll at next boot**, in **Edit VM → Enrollment**, does the same once, the next time the VM starts. It clears itself after that attempt, whether it succeeds or fails.

Because each clone gets the chosen server's profile, you can keep one un-enrolled base VM and choose a different server for each batch of clones.

Both handle the full first-boot Setup Assistant walkthrough when it appears: `--random-serial` gives a clone a hardware identity macOS has never seen, so it re-runs the entire OOBE (network, Apple Account, FileVault) on its first boot. The script clicks through that before it touches the enrollment profile. macOS 27 does not do this, so a clone lands straight on the desktop and the script skips the step.

This feature is experimental, as the orange warning sign next to the field says: it drives the same System Settings screens a person would, so a macOS update that changes their wording or layout can break it. The guest must be set to English (any region): the script finds buttons and panes by their English names.

## Automation

The HTTP API and Server-Sent Events stream use the dashboard's address.

Read the current state:

```sh
curl --fail-with-body http://127.0.0.1:9000/api/vms
```

With an access token set (see [Security](#security)), add `-H "Authorization: Bearer <token>"` to every request. Use `https://` and `-k` (or `--cacert`) when HTTPS is on with a self-signed certificate.

Start a VM:

```sh
curl --fail-with-body \
  -X POST http://127.0.0.1:9000/api/run \
  -H "Content-Type: application/json" \
  -d '{"name":"<vm-name>"}'
```

The response only confirms that Tart Oven accepted the request. Watch `/api/vms` or `/events` for the actual result.

Run a guest command:

```sh
curl --fail-with-body \
  -X POST http://127.0.0.1:9000/api/exec \
  -H "Content-Type: application/json" \
  -d '{"name":"<vm-name>","command":"sw_vers"}'
```

Stream updates:

```sh
curl -N http://127.0.0.1:9000/events
```

## AI agents

Tart Oven can hand disposable macOS VMs to an AI agent such as Claude Code. The agent clones a template you prepared, runs commands in the clone, and destroys it. Nothing else on the server is reachable with an agent's token, and every VM is deleted when its lease ends, so a forgotten VM never holds one of the host's two VM slots.

### Preparing a template

Build the template once, by hand, and keep it stopped:

1. Install the Tart guest agent with **⋯ → Install Agent**, so commands work from boot without anyone logging in. Official `macos-*-base` images already have an agent, but it starts at login; run **Install Agent** once to switch it. Turn on automatic login only if your jobs need a desktop session.
2. Install whatever your projects need, such as Xcode command line tools, Homebrew and git.
3. If commands need `sudo`, enable passwordless sudo for the guest user. The agent API never sends a password.
4. Leave out credentials. Anyone who can use the agent token can read the template's contents through a clone.
5. Add `TEMPLATE` to the name (for example `agent-base-TEMPLATE`) so the scheduler never starts it.

### Turning it on

1. Generate the dashboard access token (**Configuration → Server Settings → Access token**). Agent tokens only limit access when a login is required.
2. Switch on **Display agentic AI features** under **Configuration → Add-Ons**, then in the **Agentic AI access** section switch on **Allow AI agents to lease VMs**, pick the templates agents may clone from the **Agent templates** dropdown (tick one or more existing VMs), and set the longest lease.
3. Save the configuration. Agent access only takes effect once saved.
4. Click **Create agent token** and give it a name such as `claude`. It is shown once. **How to connect an AI client**, next to the button and available as long as a token exists, shows a ready-to-paste command for Claude Code, the config block for Claude Desktop and other MCP clients, and a `curl` line to test the token. It carries the new token right after you create it, and `<agent token>` to replace later. From Terminal: `tart-oven token agent create claude`; `tart-oven token agent list` and `tart-oven token agent revoke claude` manage them.

### Connecting an agent

Claude Code, or any client that speaks the Model Context Protocol, starts Tart Oven's MCP server itself, as a subprocess; there is nothing to run by hand. Use the full path, because apps such as Claude Desktop start it with a minimal `PATH`:

```sh
claude mcp add tart-oven --scope user -e TART_OVEN_TOKEN=<agent token> -- /usr/local/bin/tart-oven mcp
```

For Claude Desktop, add this to `~/Library/Application Support/Claude/claude_desktop_config.json`, then quit and reopen Claude (other MCP clients take the same block):

```json
{
  "mcpServers": {
    "tart-oven": {
      "command": "/usr/local/bin/tart-oven",
      "args": ["mcp"],
      "env": { "TART_OVEN_TOKEN": "<agent token>" }
    }
  }
}
```

It talks to the Tart Oven on the same Mac by default. From another Mac (which needs `tart-oven` installed too), also set `TART_OVEN_URL` to the server's address, and `TART_OVEN_INSECURE=1` if it uses a self-signed certificate. **Connect an AI client** fills these in for you. The client keeps the token in plain text in its own config file.

To check the token works, `curl -s -H "Authorization: Bearer <agent token>" http://127.0.0.1:9000/api/agent/info` prints your token's name (`you`) and the templates. `401` means a wrong token; `agent_api_disabled` means agent access is off or not saved. In Claude Code, `claude mcp list` should show `tart-oven` as connected. The tools are `tart_oven_info`, `create_vm`, `vm_status`, `list_vms`, `exec`, `extend_vm` and `destroy_vm`.

Without MCP, the same operations are plain HTTP under `/api/agent/`. The server describes itself at `/api/agent/guide` (Markdown) and `/api/agent/openapi.json`:

```sh
TOKEN=<agent token>
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:9000/api/agent/info
curl -H "Authorization: Bearer $TOKEN" -X POST http://127.0.0.1:9000/api/agent/vms \
  -d '{"template":"agent-base-TEMPLATE","label":"build","ttlMinutes":60}'
curl -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:9000/api/agent/vms/<name>/wait"
curl -H "Authorization: Bearer $TOKEN" -X POST http://127.0.0.1:9000/api/agent/vms/<name>/exec \
  -d '{"command":"sw_vers"}'
curl -H "Authorization: Bearer $TOKEN" -X DELETE http://127.0.0.1:9000/api/agent/vms/<name>
```

### How it behaves

- An agent VM is cloned from an allowed template, runs headless on the shared (NAT) network, and appears on the Dashboard with an **agent** tag and its lease time in the Timer column. The scheduler never starts or stops it.
- The host runs at most two VMs at once, shared with you and with other agents. When no slot is free, creating a VM fails with `capacity`.
- A lease defaults to 60 minutes. An expired lease is checked every 30 seconds; the VM is then stopped and **deleted**, with everything inside it.
- Each VM has its own shared folder: `<shared directory>/agent/<vm name>` on the host, which is all the VM sees as `/Volumes/My Shared Files/host_resources`. An agent VM never sees the rest of the shared folder, your files or other agents' files. That is how an agent gets files in and out. It is kept for a day after the VM is gone.
- Commands run through the guest agent as the template's SSH user (set in **Edit VM**, otherwise the default from Configuration), in a fresh shell each time. Output is capped at 1 MiB per stream, and a command is abandoned after its timeout (120 seconds by default, 30 minutes at most), though processes it started can keep running in the guest.
- A VM that fails to build or boot is deleted automatically, and the reason stays available to the agent for an hour.
- If Tart Oven restarts, running agent VMs are stopped; the agent sees phase `stopped` and creates a new one.
- You can still stop, inspect or delete an agent VM from the Dashboard at any time. Tart Oven logs each agent action, with the first 100 characters of every command, in the Logs tab.

## Security

Tart Oven is an administrative control plane: whoever can reach it can run commands in your guests. By default it listens on `127.0.0.1` and needs no login. If you open it to a network, turn on both protections below. On the internet, prefer a VPN or a reverse proxy in front of it.

### Access token

In **Configuration → Server Settings**, choose **Generate token**. From then on the dashboard and API require it. The token is shown once; Tart Oven keeps only a hash, so a lost token can't be looked up, only replaced.

- Browsers show a sign-in prompt and keep an HttpOnly session for 7 days. Five wrong tries lock that address out for a minute.
- Scripts send `Authorization: Bearer <token>`. Only the page shell, the icon, and the `/api/health` and `/api/auth/*` sign-in routes work without it.
- **Rotate token** in the dashboard, or `tart-oven token generate` in Terminal, replaces the token and signs everyone out. `tart-oven token revoke` removes it. The Terminal commands work when you have lost the token, because they act on the files in `~/.tart-oven`, and the running server notices the change at once.
- Agent tokens (see [AI agents](#ai-agents)) are separate credentials that can only use `/api/agent/*`. Removing the dashboard token removes them too.
- `tart-oven stop` and `restart` keep working with a token set.

### HTTPS

In **Configuration → Server Settings**, turn on **Serve over HTTPS**, save, and restart Tart Oven (**Restart server**, or `tart-oven restart`). Tart Oven reminds you after you save.

- To use your own certificate, enter the paths of a PEM certificate and key. Tart Oven checks that they load when you save, and refuses to start if they stop loading (it never falls back to plain HTTP).
- With both paths empty, or after **Generate self-signed certificate**, Tart Oven creates a certificate in `~/.tart-oven/tls`, valid for a year and renewed automatically within 30 days of expiry. Browsers warn about a self-signed certificate; compare the SHA-256 fingerprint shown in Server Settings before accepting it.
- Open the dashboard at `https://` after the restart. The `tart-oven` command detects HTTPS by itself.
- If a bad certificate stops the server, set `"tlsEnabled": false` in `state.json` (while the server is stopped) and start it again.

Also note:

- The access token and HTTPS protect the dashboard only; guests and the host are not otherwise isolated.
- Guest commands can execute arbitrary shell commands.
- Stored SSH passwords and Jamf invitation values are local but unencrypted.
- SSH and SFTP fallback do not verify guest host keys, so use them only on a trusted VM network.

## Troubleshooting

### The dashboard does not open

Run:

```sh
tart-oven status
tart-oven open
```

Check the application log:

```sh
tail -n 100 "$HOME/Library/Logs/tart-oven.log"
```

Package-launch output is written to:

```text
/Users/Shared/tart-oven.out.log
/Users/Shared/tart-oven.err.log
```

### Tart is missing

Use **Install Tart** in the dashboard. The current upstream Homebrew command is:

```sh
brew install openai/tools/tart
```

The default Tart Oven binary path is `/Applications/tart.app/Contents/MacOS/tart`. If your installation differs, update **Configuration → Tart Settings → Advanced → Tart binary path**.

### A pull reports insufficient disk space

Tart Oven requires at least 25 GiB free on the filesystem containing **VM storage path**. Free space or choose another storage path, then retry.

### A VM starts but gets no IP

Tart Oven uses bridged networking by default.

Check that:

- The selected Wi-Fi or Ethernet interface is active.
- The LAN has a working DHCP server.
- **Configuration → Tart Settings → Network interface** matches the connected interface.
- **Boot timeout (s)** is long enough for the guest.

### A VM gets an IP but has no internet access

The guest picks up a DHCP lease and looks configured (check inside the
guest: an active interface with a valid IP/DNS), but it can't reach its own
gateway — `ping`/`curl` to the gateway or anything beyond it fails with
"Host is down" or "No route to host". This is typically an enterprise
Wi-Fi network enforcing client or MAC isolation: the access point accepts
the host Mac's own MAC address but silently drops traffic from the guest's
second (bridged) MAC, since to the network it looks like a second device.
Home networks and most wired switches don't do this, which is why the same
VM can work fine on one network and fail on another.

There's no Mac-side fix for this — it's enforced by the network. Switch
**Configuration → Tart Settings → Network interface** to **Shared (NAT)**:
guest traffic then routes out through the host's own already-connected
interface instead of appearing as a separate device on the wire. The
guest loses its own LAN-reachable IP in this mode (no direct SSH/MDM
reachability from other devices), but gets full outbound internet access.

### Guest commands fail

For an official base image, wait for the guest to finish booting and retry **Refresh info**.

For a custom image:

- Install the bundled Tart guest agent package with **⋯ → Install Agent** (requires SSH), or manually from the VM's shared folder (see **VM Management → Tart guest agent**), or
- Enable **Allow SSH fallback for guest commands** and follow the **SSH setup guide**.

### Screen Sharing fails

Make sure the VM has an IP and Screen Sharing is enabled inside the guest under **System Settings → General → Sharing**.

The curated Cirrus Labs macOS images use `admin` / `admin`.

### A start is deferred for critical memory pressure

Tart Oven blocks new starts while the latest macOS memory-pressure sample is critical. Running VMs are left alone. Reduce host load or stop an unused VM, then retry after pressure falls.

The HTTP request may still return `{"ok":true}` because startup runs in the background. Check the VM's error text in the Dashboard.

### A headless host cannot start a VM

On macOS 15 or later, Tart may require the host user's `login.keychain` to exist and be unlocked. See the [Tart headless-host guidance](https://tart.run/faq/#headless-machines).

## Uninstall Tart Oven

Run `sudo tart-oven uninstall` in Terminal. It shows what it will remove, asks `Continue? [y/N]`, then stops Tart Oven and removes the app, its launch agent, the `tart-oven` command, the settings in `~/.tart-oven` (tokens, HTTPS certificate, sign-in), the logs, the guest agent files it staged in the shared folder, and the installer receipt. It keeps Tart and all your VMs and downloaded images.

```bash
sudo tart-oven uninstall            # remove Tart Oven, keep Tart and your VMs
sudo tart-oven uninstall --all      # also delete every VM and the downloaded images
sudo tart-oven uninstall --yes      # no question, for scripts and Jamf Pro
```

`--all` also deletes every VM in your VM storage folder and Tart's image cache in `~/.tart`. It refuses while a VM is running, and you must type `DELETE` to confirm (or pass `--yes`). It only deletes a VM storage folder inside `/Users/Shared`, inside your home folder (but not Documents, Library or another standard folder), or inside a disk in `/Volumes`. A storage path anywhere else, a whole disk, or a symbolic link is refused and nothing is removed.

It does not remove Tart (`brew uninstall tart` if you installed it with Homebrew) or a guest agent installed inside a VM.

## Build from source

Building requires Go 1.24.3 or later.

```sh
git clone https://github.com/vbnin/tart-oven.git
cd tart-oven
go build -o tart-oven ./cmd/tart-oven
./tart-oven -listen 127.0.0.1:9000
```

The source-run process stores state in `~/.tart-oven/state.json`.

To build the installer package for distribution, including the bundled guest agent:

```sh
# Build the guest agent PKG. It is always unsigned: the binary keeps its upstream
# Cirrus Labs signature, so none of your own Developer ID ends up on the VM.
./packaging/build-agent-pkg.sh

# Build the Tart Oven PKG (includes the guest agent)
./packaging/build-pkg.sh
```

Run both test suites after changing frontend or backend code:

```sh
go test ./... && node web/index_ui_test.js
```

## Support and license

Report bugs through the [GitHub issue tracker](https://github.com/vbnin/tart-oven/issues).

Tart Oven is released under the [MIT License](LICENSE).

Tart and the Tart guest agent are separate projects under their own licenses (FSL-1.1-ALv2). The guest agent installer bundled with Tart Oven keeps its upstream license.

## Screenshots

<p align="center">
  <img src="assets/screenshots/create-vms.png" alt="VM Management: clone VMs from a template" width="900">
</p>

<p align="center">
  <img src="assets/screenshots/edit-vm.png" alt="Edit VM: CPU, memory, display, hostname and SSH settings" width="900">
</p>

<p align="center">
  <img src="assets/screenshots/terminal.png" alt="The VM terminal: run commands in a guest through the guest agent" width="900">
</p>

<p align="center">
  <img src="assets/screenshots/configuration.png" alt="Configuration: Server Settings with the listen address" width="900">
</p>

