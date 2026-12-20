<div align="center">

# 🦖 RAPTOR DOWNLOAD MANAGER

### DOWNLOAD SMARTER. STAY IN CONTROL.

A modern download experience for Windows — designed to keep your downloads organized, manageable, and easy to follow.

<br />

<a href="https://github.com/wtfchampion/Raptor-Download-Manager/releases/latest">
  <img src="https://img.shields.io/badge/GET_RAPTOR-LATEST_RELEASE-5865F2?style=for-the-badge" alt="Get Raptor" />
</a>
<img src="https://img.shields.io/badge/PLATFORM-WINDOWS-2D9CDB?style=for-the-badge" alt="Windows" />
<img src="https://img.shields.io/badge/MADE_BY-CHAMP_STUDIO-8B5CF6?style=for-the-badge" alt="Made by Champ Studio" />

<br />

[**Download**](https://github.com/wtfchampion/Raptor-Download-Manager/releases/latest) · [**Champ Studio on Telegram**](https://t.me/Champ_Studio)

</div>

---

## Meet Raptor

Downloads shouldn't be difficult to manage. **Raptor Download Manager** brings the tools you need into one clean, focused Windows application — so you can spend less time managing downloads and more time getting things done.

Add direct HTTP or HTTPS links, organize them into queues, and keep an eye on progress, speed, and network routes from one place.

## ✨ Features at a glance

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>📥 Flexible Downloading</h3>
      Add one link or a batch, pause and resume jobs, adjust priorities, and track progress. Parallel segments and resume depend on server support.
    </td>
    <td width="50%" valign="top">
      <h3>🗂️ Custom Queues</h3>
      Organize downloads with separate folders, concurrency limits, proxy policies, and daily schedules.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>🕒 Scheduled Downloads</h3>
      Run queues in daily time windows, including windows that continue past midnight.
    </td>
    <td width="50%" valign="top">
      <h3>⚡ Speed Controls</h3>
      Set a shared bandwidth limit for active downloads and connections.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>🌐 Browser Integration</h3>
      Send direct downloads or selected page links from Chrome and Firefox to a chosen queue.
    </td>
    <td width="50%" valign="top">
      <h3>🛡️ Proxy Support</h3>
      Use the Windows proxy, connect directly, or configure a SOCKS5 proxy globally or per queue.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>📊 Download Activity</h3>
      Review daily download totals and average speeds across selectable date ranges.
    </td>
    <td width="50%" valign="top">
      <h3>🔄 Network Routing</h3>
      Choose preferred Windows network adapters and configure daily adapter rules.
    </td>
  </tr>
</table>

## 🎯 Built for a smoother workflow

- **Stay organized** — Filter and search downloads, set priorities, and move jobs between queues.
- **Stay in control** — Choose simultaneous download and per-file connection limits, set a speed cap, and select download folders.
- **Stay informed** — See live transfer rates, estimated time remaining, adapter status, and daily activity charts.
- **Pick up where you left off** — Resume interrupted transfers when the server provides the support needed to continue safely.

## 🚀 Get started

1. Download the latest Windows executable from [**Releases**](https://github.com/wtfchampion/Raptor-Download-Manager/releases/latest).
2. Run Raptor Download Manager.
3. Select **Add link** (or press **Ctrl+L**) and enter a direct HTTP or HTTPS download URL. You can also paste multiple links or drag links into the window.

### Connect your browser

Raptor supports **Google Chrome** and **Mozilla Firefox**. In Raptor, open **Settings → Extensions**, choose **Set up Chrome** or **Set up Firefox**, then follow the on-screen instructions to load the extension.

- **Chrome:** Enable Developer mode on `chrome://extensions` and load the unpacked extension folder shown by Raptor.
- **Firefox:** Load the provided `manifest.json` as a temporary add-on from `about:debugging`. Firefox removes temporary add-ons when it restarts, so load it again after restarting the browser.

The extension sends direct links and selected page links to Raptor. Downloads that require an authenticated browser session should be started in the browser itself. Run extension setup again if you move the Raptor executable.

## ⚙️ Requirements and notes

- Raptor is a **Windows** application. The release page contains the available builds.
- Raptor downloads direct **HTTP and HTTPS** links; it does not extract links from authenticated browser sessions.
- Parallel connections and resuming partial downloads are used only when the server supports them. Some servers allow only a single connection or do not allow safe resuming.
- Leave Raptor running for scheduled queues. Queue schedules use the Windows clock.

## 🛠️ Build from source

Install **Go 1.23 or later** on Windows, then run `Builder.cmd` from the project folder. The builder creates a Windows executable and a SHA-256 checksum in `dist`. Set `RAPTOR_BUILD_ARCH` to `amd64` or `arm64` to choose the target architecture.

## 💜 Made by Champ Studio

Raptor is developed by **Champ Studio**, with a focus on creating practical, polished software for Windows.

| | |
|:--|:--|
| **Studio** | [Champ Studio](https://t.me/Champ_Studio) |
| **Developers** | [wtfchampion](https://github.com/wtfchampion) · [Netrois](https://github.com/Netrois) |
| **Get Raptor** | [View all releases](https://github.com/wtfchampion/Raptor-Download-Manager/releases) |
| **License** | [Apache License 2.0](LICENSE) |

---

<div align="center">

### 🦖 Raptor Download Manager

**Your downloads. Your workflow. Your control.**

Made with care by **Champ Studio**.

</div>
