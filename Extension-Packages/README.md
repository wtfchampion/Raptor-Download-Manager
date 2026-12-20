# Raptor Browser Integration

The Chrome and Firefox ZIP files can be distributed separately. Recipients still need Raptor Download Manager installed on Windows; the extension talks to the installed app using native messaging.

1. Open Raptor and run **Settings → Extensions → Set up Chrome** or **Set up Firefox** once to register its executable. If the app was moved, open it from its new location or run setup again.
2. Extract the ZIP for your browser to a permanent location.
   - **Chrome:** Open `chrome://extensions`, turn on **Developer mode**, choose **Load unpacked**, and select the extracted folder containing `manifest.json`. If Raptor is already loaded from another folder, remove the old copy first to avoid a duplicate extension ID.
   - **Firefox:** Open `about:debugging#/runtime/this-firefox`, choose **Load Temporary Add-on**, and select the extracted `manifest.json`. This unsigned build must be loaded again after restarting Firefox.
3. Reload open web pages. Click the extension's toolbar icon to check the connection. **OK** means Raptor answered; hover over the icon for details when it shows **!**.

For updates, replace the files in the same folder, reload the extension in the browser, then reload the web pages. You can rebuild these packages without rebuilding the EXE by running `powershell.exe -NoProfile -File tools\package-extensions.ps1` from the project folder.
