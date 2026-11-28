import AppKit
import WebKit

/// The app window: a WKWebView showing the bridge's existing React UI.
///
/// Closing the window hides it rather than quitting. The bridge keeps running
/// (usually as the LaunchAgent) and notifications keep arriving — the same
/// behaviour as Mail or Messages.
final class MainWindowController: NSObject, NSWindowDelegate, WKNavigationDelegate,
    WKUIDelegate, WKScriptMessageHandler, WKScriptMessageHandlerWithReply
{
    private(set) var window: NSWindow!
    private var webView: WKWebView!
    private var retryTimer: Timer?

    /// Reported by the web UI so notifications for the chat on screen can be
    /// suppressed. nil when no chat is open.
    var onVisibleChatChange: ((String?) -> Void)?
    var onFocusChange: ((Bool) -> Void)?

    override init() {
        super.init()
        buildWindow()
    }

    private func buildWindow() {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .default()
        // Lets the React app tell us which chat is on screen.
        config.userContentController.add(self, name: "app")

        // Reply-capable channel: the page awaits a value back. Used for the
        // Touch ID unlock, which must return a token (or an error) to JS.
        config.userContentController.addScriptMessageHandler(
            self, contentWorld: .page, name: "appAsync")

        // Tells the web UI it is running inside the native shell, so it stops
        // offering its own web-notification prompt (see useDesktopNotifications).
        config.userContentController.addUserScript(
            WKUserScript(
                source: "window.__WA_NATIVE_SHELL__ = true;",
                injectionTime: .atDocumentStart,
                forMainFrameOnly: true))

        webView = WKWebView(frame: .zero, configuration: config)
        webView.navigationDelegate = self
        // Without a UI delegate, WebKit shows no alert() and confirm() always
        // says "Cancel", so Archive, Delete and Merge would do nothing.
        webView.uiDelegate = self
        webView.allowsBackForwardNavigationGestures = false
        webView.setValue(false, forKey: "drawsBackground")

        let frame = NSRect(x: 0, y: 0, width: 1280, height: 860)
        // A normal title bar, not fullSizeContentView: the web UI draws its own
        // header row at the very top, which the traffic lights would sit on top of.
        window = NSWindow(
            contentRect: frame,
            styleMask: [.titled, .closable, .miniaturizable, .resizable],
            backing: .buffered,
            defer: false)
        window.title = "WhatsApp Bridge"
        window.delegate = self
        window.contentView = webView
        window.minSize = NSSize(width: 900, height: 600)
        window.setFrameAutosaveName("WhatsAppBridgeMain")
        window.isReleasedWhenClosed = false
        window.center()
    }

    func show() {
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        setPageVisible(true)
    }

    func load() {
        webView.load(URLRequest(url: Config.baseURL))
    }

    /// Ask the React app to switch to a chat. Handled by the listener added in
    /// web/src/main.tsx; harmless if that listener is not present.
    func openChat(_ jid: String) {
        show()
        let escaped =
            jid.data(using: .utf8)?.base64EncodedString() ?? ""
        let js = """
            window.dispatchEvent(new CustomEvent('wa-open-chat', {
              detail: decodeURIComponent(escape(atob('\(escaped)')))
            }));
            """
        webView.evaluateJavaScript(js) { _, err in
            if let err { log("openChat failed: \(err.localizedDescription)") }
        }
    }

    func reload() {
        webView.reload()
    }

    /// Tells the page whether it is actually on screen.
    ///
    /// We do not rely on WKWebView's own `document.visibilityState` for a
    /// window that has been ordered out — WebKit does not reliably report a
    /// hidden window as hidden, which would leave every poller in the React
    /// app running all day for a window nobody can see. This is the explicit
    /// signal; `usePoll` listens for it.
    private func setPageVisible(_ visible: Bool) {
        let js = """
            window.__WA_APP_VISIBLE__ = \(visible);
            window.dispatchEvent(new CustomEvent('wa-visibility', {
              detail: { visible: \(visible) }
            }));
            """
        webView.evaluateJavaScript(js, completionHandler: nil)
    }

    // MARK: WKNavigationDelegate

    func webView(
        _ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!,
        withError error: Error
    ) {
        // Most likely the bridge is still starting. Keep retrying quietly.
        log("web view load failed: \(error.localizedDescription) — retrying")
        retryTimer?.invalidate()
        retryTimer = Timer.scheduledTimer(withTimeInterval: 2, repeats: false) { [weak self] _ in
            self?.load()
        }
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        retryTimer?.invalidate()
        retryTimer = nil
        // A reload resets window.__WA_APP_VISIBLE__ — restate it.
        setPageVisible(window.isVisible && !window.isMiniaturized)
    }

    // MARK: WKUIDelegate

    /// alert(): a sheet on the window with one OK button.
    func webView(
        _ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String,
        initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping () -> Void
    ) {
        let alert = NSAlert()
        alert.messageText = message
        alert.addButton(withTitle: "OK")
        alert.beginSheetModal(for: window) { _ in completionHandler() }
    }

    /// confirm(): a sheet with OK and Cancel. OK returns true.
    func webView(
        _ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String,
        initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (Bool) -> Void
    ) {
        let alert = NSAlert()
        alert.messageText = message
        alert.addButton(withTitle: "OK")
        alert.addButton(withTitle: "Cancel")
        alert.beginSheetModal(for: window) { resp in
            completionHandler(resp == .alertFirstButtonReturn)
        }
    }

    /// prompt(): a sheet with a text field. Cancel returns nil.
    func webView(
        _ webView: WKWebView, runJavaScriptTextInputPanelWithPrompt prompt: String,
        defaultText: String?, initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping (String?) -> Void
    ) {
        let alert = NSAlert()
        alert.messageText = prompt
        let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 300, height: 24))
        field.stringValue = defaultText ?? ""
        alert.accessoryView = field
        alert.addButton(withTitle: "OK")
        alert.addButton(withTitle: "Cancel")
        alert.beginSheetModal(for: window) { resp in
            completionHandler(resp == .alertFirstButtonReturn ? field.stringValue : nil)
        }
    }

    // MARK: WKScriptMessageHandler

    func userContentMessage(_ body: Any) {
        guard let dict = body as? [String: Any] else { return }
        if dict["type"] as? String == "visible-chat" {
            onVisibleChatChange?(dict["jid"] as? String)
        }
    }

    func userContentController(
        _ controller: WKUserContentController, didReceive message: WKScriptMessage
    ) {
        userContentMessage(message.body)
    }

    /// Async channel. Returns a value to the awaiting JS promise.
    func userContentController(
        _ controller: WKUserContentController,
        didReceive message: WKScriptMessage,
        replyHandler: @escaping (Any?, String?) -> Void
    ) {
        guard let dict = message.body as? [String: Any],
            let type = dict["type"] as? String
        else {
            replyHandler(nil, "malformed message")
            return
        }

        switch type {
        case "biometrics-available":
            replyHandler(NativeUnlock.available(), nil)

        case "native-unlock":
            // No pin_passed_token means "use Touch ID" (the normal path);
            // supplying one means Touch ID failed and the user fell back.
            let pinToken = dict["pin_passed_token"] as? String
            NativeUnlock.unlock(pinPassedToken: pinToken) { result in
                switch result {
                case .success(let token):
                    replyHandler(["unlock_token": token], nil)
                case .failure(let f):
                    switch f {
                    case .cancelled:
                        replyHandler(nil, "cancelled")
                    case .biometricsUnavailable(let m),
                        .authFailed(let m),
                        .keyUnavailable(let m),
                        .bridge(let m):
                        log("native unlock failed: \(m)")
                        replyHandler(nil, m)
                    }
                }
            }

        default:
            replyHandler(nil, "unknown message type \(type)")
        }
    }

    // MARK: NSWindowDelegate

    /// Hide instead of close — the bridge and its notifications stay alive.
    func windowShouldClose(_ sender: NSWindow) -> Bool {
        // Park the web app before hiding: with the window ordered out its
        // pollers would otherwise keep the WebContent process busy all day.
        setPageVisible(false)
        window.orderOut(nil)
        NSApp.setActivationPolicy(.accessory)  // drop the dock icon while hidden
        return false
    }

    func windowDidMiniaturize(_ notification: Notification) {
        setPageVisible(false)
    }

    func windowDidDeminiaturize(_ notification: Notification) {
        setPageVisible(true)
    }

    func windowDidBecomeKey(_ notification: Notification) {
        onFocusChange?(true)
    }

    func windowDidResignKey(_ notification: Notification) {
        onFocusChange?(false)
    }
}
