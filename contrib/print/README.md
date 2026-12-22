# contrib/print

One shell script and a Swift program beside it, run by hand in a builder's or
reviewer's session, so that both check how a page prints the same way.

**print** takes an engine, a URL and a file, writes the page as a PDF and prints
one line, the count of its pages and the size of the first one in points:

```sh
contrib/print/print <chrome|webkit> <url> <file>
# 14 pages 960x540 pt
```

`chrome` is headless Chrome's `--print-to-pdf`, with no header and footer. It
takes the page's own `@page` size and margin, so a deck comes out at its slides'
size. Chrome is the executable `PRINT_CHROME` names; unset, it is the first of
`google-chrome`, `google-chrome-stable`, `chromium` and `chromium-browser` on
`PATH`, else the macOS application. It runs against a throwaway profile, so the
print never touches the operator's own.

`webkit` is `webkit.swift`, compiled for the run: the print operation of a
`WKWebView` in a window that is never shown, with the page's scripts off and
nothing sent to the desktop. A page that moves on by a `meta refresh` is printed
once, as it first loaded. It needs macOS and `swift` (Xcode or its command line
tools) and is refused without them, saying why. **It is WebKit's print path, not
Safari's Print menu**, which a session cannot script; check a print in Safari
itself by hand.

WebKit ignores the page's `@page` size and prints on the paper it is given:

| Setting | Values | Default |
| --- | --- | --- |
| `PRINT_PAPER` | `a4` or `letter` | `a4` |
| `PRINT_LANDSCAPE` | `1` turns the paper, `0` does not | `0` |
| `PRINT_MARGIN` | points on each side | `0` |

A page's own `@page` margin wins over `PRINT_MARGIN`, as it does in the print
of a browser: the deck frame sets `margin:0`, so the setting changes nothing on
a deck. `chrome` refuses a value in any of the three, rather than print as if it
were unset.

It refuses an engine that is neither, a URL that is not `http://` or `https://`,
a page that is not there and a file that cannot be written (a symbolic link
among them), with the reason, before any browser starts. The page is fetched
first with `curl`, which must be on `PATH`; one that answers 4xx or 5xx is not
there, and a loopback page is fetched past the proxy, as by `contrib/shot`.

The browser gets `PRINT_TIMEOUT` seconds to finish, a minute when that is unset;
a slower print fails with `print: chrome did not finish within ...` (or
`webkit`), after what the browser said, and no browser or helper is left
running. Compiling `webkit.swift` is not counted in it. Chrome's own messages go
to stderr, so stdout holds the one line.

The pages are counted with PDFKit, by the same Swift program, where there is
`swift`, and with poppler's `pdfinfo` where there is not, as on Linux. With
neither the PDF is written, and `print` exits 1 saying its pages are not counted.

## The sample deck

The deck frame alone is no deck: its fragment is what
`packs/testdata/deck-fragment.html` holds. Dress it as the frame's contract
says, from a yardr checkout, and serve the directory on a free loopback port:

```sh
d=$(mktemp -d)
sed -e '/<!--yardr:content-->/{' -e 'r packs/testdata/deck-fragment.html' -e 'd' -e '}' \
  -e 's/<!--yardr:title-->/A deck/' -e 's|<title>untitled</title>|<title>A deck</title>|' \
  packs/pageframe/frames/deck.html >"$d/deck.html"
python3 -u -m http.server -b 127.0.0.1 -d "$d" 0 &   # prints the port it took
```

Then print it, with that port filled in, and stop the server:

```sh
contrib/print/print chrome http://127.0.0.1:<port>/deck.html "$d/chrome.pdf"
PRINT_PAPER=letter PRINT_LANDSCAPE=1 \
  contrib/print/print webkit http://127.0.0.1:<port>/deck.html "$d/webkit.pdf"
kill %1
```

The sample has 10 slides, four of them with notes, so 14 pages: one for each
slide and one for each slide's notes.
