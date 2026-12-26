// webkit.swift is contrib/print's WebKit engine and its page counter: print
// compiles it with swiftc and runs it.
//
//	webkit print <url> <file> <a4|letter> <landscape 0|1> <margin>
//	webkit count <file>
//
// print loads the page in a WKWebView, in a window of this process that is
// never shown, with the page's own scripts off and no website data kept, and
// prints it to <file> with the view's own print operation: WebKit's print path,
// which is not Safari's Print menu. count prints `<n> pages <w>x<h> pt`, with
// the size a reader sees of the first page, its rotation applied.
import AppKit
import PDFKit
import WebKit

func die(_ message: String) -> Never {
    FileHandle.standardError.write(Data("print: \(message)\n".utf8))
    exit(1)
}

func count(_ file: String) {
    guard let pdf = PDFDocument(url: URL(fileURLWithPath: file)), let page = pdf.page(at: 0) else {
        die("\(file): is not a PDF with pages")
    }
    var size = page.bounds(for: .mediaBox).size
    if page.rotation % 180 != 0 { size = CGSize(width: size.height, height: size.width) }
    print("\(pdf.pageCount) pages \(Int(size.width.rounded()))x\(Int(size.height.rounded())) pt")
}

final class Printer: NSObject, WKNavigationDelegate {
    private let url: URL
    private let file: String
    private let info = NSPrintInfo()
    private let window: NSWindow
    private let web: WKWebView
    private var printing = false

    init(url: URL, file: String, paper: NSSize, landscape: Bool, margin: CGFloat) {
        self.url = url
        self.file = file
        // The paper is set before the orientation, which swaps its sides.
        info.paperSize = paper
        info.orientation = landscape ? .landscape : .portrait
        info.topMargin = margin
        info.bottomMargin = margin
        info.leftMargin = margin
        info.rightMargin = margin
        info.isHorizontallyCentered = false
        info.isVerticallyCentered = false
        info.jobDisposition = .save
        // An absolute URL: a relative one has no scheme, which CoreFoundation
        // complains of.
        info.dictionary()[NSPrintInfo.AttributeKey.jobSavingURL] = URL(fileURLWithPath: file).absoluteURL
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.defaultWebpagePreferences.allowsContentJavaScript = false
        let frame = NSRect(origin: .zero, size: info.paperSize)
        web = WKWebView(frame: frame, configuration: config)
        window = NSWindow(contentRect: frame, styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentView = web
        super.init()
        web.navigationDelegate = self
    }

    func start() {
        web.load(URLRequest(url: url))
    }

    // A page can move the view on once it has loaded, with a meta refresh, and
    // each load would finish here again: a second print would write the same
    // file beside the first, which can leave a file that is no PDF. Nothing
    // navigates the view once the print has begun, so the page is printed once,
    // as it first finished loading.
    func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        decisionHandler(printing ? .cancel : .allow)
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        // A port WebKit blocks has been seen to load as about:blank, with no
        // error, on a macOS version that was not recorded: that blank page is not
        // the one asked for. On macOS 27 the navigation fails instead.
        guard webView.url?.scheme?.hasPrefix("http") == true else {
            die("\(url.absoluteString): WebKit did not load it (a port it blocks?)")
        }
        printing = true
        let operation = webView.printOperation(with: info)
        operation.showsPrintPanel = false
        operation.showsProgressPanel = false
        // The view it prints from has no frame of its own until it is given
        // one, and prints nothing without.
        operation.view?.frame = webView.bounds
        operation.runModal(for: window, delegate: self, didRun: #selector(printed(_:success:context:)), contextInfo: nil)
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        die("\(url.absoluteString): WebKit did not load it: \(error.localizedDescription)")
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        die("\(url.absoluteString): WebKit did not load it: \(error.localizedDescription)")
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        die("\(url.absoluteString): WebKit's page process ended")
    }

    @objc private func printed(_ operation: NSPrintOperation, success: Bool, context: UnsafeMutableRawPointer?) {
        if !success { die("\(file): WebKit could not print to it") }
        exit(0)
    }
}

let args = Array(CommandLine.arguments.dropFirst())
switch args.first {
case "count" where args.count == 2:
    count(args[1])
case "print" where args.count == 6:
    guard let url = URL(string: args[1]) else { die("\(args[1]): is not a URL") }
    let paper = args[3] == "letter" ? NSSize(width: 612, height: 792) : NSSize(width: 595.28, height: 841.89)
    guard let margin = Double(args[5]) else { die("PRINT_MARGIN=\(args[5]) is not a number of points") }
    // The paper's shorter side limits it, whichever way the paper is turned.
    guard margin * 2 < paper.width else { die("PRINT_MARGIN=\(args[5]) leaves nothing of the page") }
    // Nothing reaches the desktop: AppKit would otherwise take each argument for
    // a file to open and could say so in an alert, and a prohibited process has
    // no Dock icon or menu and is never activated.
    UserDefaults.standard.register(defaults: ["NSTreatUnknownArgumentsAsOpen": "NO"])
    let app = NSApplication.shared
    app.setActivationPolicy(.prohibited)
    let printer = Printer(url: url, file: args[2], paper: paper, landscape: args[4] == "1", margin: CGFloat(margin))
    printer.start()
    app.run()
default:
    die("webkit print <url> <file> <a4|letter> <0|1> <margin>, or webkit count <file>")
}
