# Raptor Download Manager

Raptor Download Manager is an English-language Windows download manager written in Go by **Champ Studio**. Developers: [wtfchampion](https://github.com/wtfchampion) and [Netrois](https://github.com/Netrois). [Telegram](https://t.me/Champ_Studio)

## Use Raptor

- Run the EXE. Use **Add link**, press **Ctrl+L**, paste into the main workspace, or drag an HTTP/HTTPS link from your browser into the window.
- Choose **⋯ → Paste multiple links** for batches. Review the extracted links, deselect any you don't want, and pick a queue. Batch files from the same site go in a subfolder named after that site. Raptor checks sizes before downloading when the server reports them.
- Create a queue using **+** in the sidebar. Click a row for details, Ctrl-click to toggle selection, and Shift-click to select a range. Use **Move to queue** to organize existing downloads and **Clear finished** to remove completed and failed entries from the current list. Completed files stay on disk.
- Start a queue to retry unfinished files in list order. Use **Raise priority** or **Lower priority** to change that order. Use a row's play button to start that file even when the queue is paused or outside its schedule. **In progress** includes queued and paused files; **Downloading** shows active transfers.
- Click the speed button in the footer to select **Unlimited**, **1 MB/s**, **2 MB/s**, **5 MB/s**, or add a custom preset. The limit applies across all active transfers. One MB is 1,000,000 bytes.
- Open **Settings** to change the theme, accent color, row density, destination folder, simultaneous downloads, and connections per file (4, 8, 16, or 32; default 16). Increasing a limit makes slots available immediately. Lowering it lets ongoing work finish before starting more. Queues and settings are saved in your Windows profile. Manual queues start paused after an app restart.
- Go to **Settings → Proxy settings** to use Windows proxy settings, connect directly, or enter a custom SOCKS5 server. Use the queue checkboxes or **Queue settings → Proxy policy** to control which queues use it.
- **Fallback after connection failures** in **Proxy settings** can retry a transfer using the Windows proxy or a separate SOCKS5 server after the configured number of retryable failures. New transfers use the saved policy.
- Select **Download activity** in the sidebar to see daily download totals and average speed over 7, 30, 90 or 365 days on a separate page. Raptor records activity from this version onward.
- Double-click any download row to open **Transfer Details** below the list. It shows the file size, downloaded bytes, speed, estimated time left, source domain and original URL. During a segmented download, colored regions show where bytes have arrived and which ranges are active.
- Select a queue and open **Queue settings** to set a separate destination, a per-queue simultaneous download limit, and daily start/stop times. The global download limit still applies across all queues. Pending files use the current queue destination; files that have started keep their existing path.
- Schedules use the Windows clock, support overnight windows, and pause and requeue active transfers when the scheduled period ends. Outside the schedule, **Start queue** immediately runs unfinished files in list order. The regular schedule takes over when its next period begins. Scheduled downloads require Raptor to be running and Windows to be awake.
- In **Queue settings**, enable **Shut down Windows when this queue finishes** to shut down after every file in that queue has completed. It is off by default. Other queues may still have downloads in progress when Windows shuts down.
- Closing the window keeps Raptor, its queues, and scheduled work running in the background. Click the Raptor icon in the Windows notification area or run the EXE again to reopen the window. Right-click the icon and select **Quit Raptor** to stop the app and save transfer progress.

## Browser extensions

In **Settings → Extensions**, click **Set up Chrome** or **Set up Firefox**. Raptor registers the current executable, opens the browser's extension page, and copies the path you'll need to paste. When updating, run setup again, reload the extension, and refresh any open web pages.

Standalone browser packages and installation instructions are in [Extension-Packages](Extension-Packages/README.md). Click the extension's toolbar icon to check whether it can reach Raptor.

- **Chrome:** Turn on **Developer mode**, choose **Load unpacked**, and paste the copied folder path into the folder picker. If already installed, use **Reload** on its card.
- **Firefox:** Choose **Load Temporary Add-on** and paste the copied manifest path into the file picker. This build is unsigned; repeat the setup after each Firefox restart.

Select multiple links with the mouse and click **Download links** to review them together in Raptor. A direct file link the extension recognizes opens Raptor before a browser download starts. When a site reveals the download only after its response, the browser may briefly show an entry. The extension removes that entry after Raptor accepts it. Choose a queue and select **Start now**, **Add for later**, or **Keep in browser**. The extension does not send cookies or request bodies; use the browser for session-only links, generated files, and downloads requiring login.

Raptor makes HTTP/HTTPS requests without copying browser login cookies. If a server supports byte ranges and provides a strong ETag or a usable Last-Modified validator, Raptor downloads ranges in parallel and saves both finished ranges and partial progress across interruptions. It retries temporary network failures with a delay between attempts. Transfers without safe resume support may start over. On upgrades, Raptor reuses the existing profile. On new installs, partial files are kept under `%LOCALAPPDATA%\Champ Studio\Raptor Download Manager\temp` until completion.

Choose a different location in **Settings → General → Temporary download folder**. Clear the field to use the default. Downloads that have already started keep their temporary files in their original folder so they can resume.

## Use more than one internet connection

Connect each internet source to Windows as its own adapter (for example two Ethernet adapters, Ethernet plus Wi-Fi, or USB tethering plus Ethernet). Each source must provide its own usable route to the internet. If connecting another computer or phone by cable, enable internet sharing or tethering on that device first. Two adapters plugged into the same router generally share the same internet bandwidth.

1. Click **Connections** in the footer. Select the adapters you want to use. **Check internet** requests a small test file from Microsoft's connectivity endpoint on each adapter.
2. Add **Daily adapter rules** to use a specific adapter during set hours. Rules cannot overlap. Outside a rule Raptor uses the default selection. You can override both for a particular download when adding it, from **Transfer Details**, or with **Adapter** in the selection toolbar. An active transfer reconnects when its chosen route changes; servers without safe resume support may require restarting the file.
3. Start a queue. For eligible files, Raptor schedules byte ranges across the selected interfaces and retries failed chunks on alternate selected interfaces. Small files may finish before every adapter has work. A non-range download uses one working selected interface.

Raptor can use routes that Windows exposes; it does not turn ordinary LAN devices into internet gateways or alter system routing. Bandwidth gains depend on independent uplinks, server limits, file size and storage speed. Raptor refreshes adapter availability automatically, recognizes an adapter that returns under the same Windows name, and uses the Windows default route while no preferred adapters are available.

**Identify ISPs** in **Connections** looks up the public address of each adapter via Cloudflare and sends that public address to RIPEstat to find the announcing network (ASN). VPNs, shared gateways and reseller arrangements can show the public network operator rather than the ISP on your bill.

## Build for Windows

Use Go 1.23 or later from the official Go download page. Double-click **Builder.cmd** and enter a version (the default is **1.24.11**). The EXE and its SHA-256 file appear in **dist**. The version is also shown in **About Raptor**. The builder uses the Go module proxy and checksum database with dependencies pinned in go.mod and go.sum.

The builder converts `logo.png` into a multi-size Windows icon and embeds it in the EXE. It obtains the pinned `github.com/akavel/rsrc` v0.10.2 resource generator through the official Go module proxy and checksum database. Replace `logo.png` before building to update the interface and executable icon together.

Run **Cleanup.bat** before sharing the source. It removes `dist`, local build caches and tools, generated Windows resources, and packaged extension copies. It keeps the source, unpacked extensions under `extensions`, and installation instructions. Run `Cleanup.bat --preview` to list the paths first. If you relied on the bundled Go toolchain, install Go before rebuilding.

For automation, set **RAPTOR_BUILD_VERSION** to skip the prompt and **RAPTOR_BUILD_ARCH=arm64** if needed. The default target is **amd64**. The custom window frame uses Microsoft's WebView2 Runtime. Without it, Raptor opens an app window with the browser's window controls.
