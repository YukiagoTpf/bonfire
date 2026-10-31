/// A terminal grid fed with herdr's frames (docs/architecture.md §5.5).
///
/// herdr redraws its own grid, so frames use only a few sequences: cursor
/// position (CSI H), SGR, clear screen (CSI 2J), synchronized output and
/// cursor visibility (CSI ? 2026/25 h/l), cursor shape (CSI SP q), and OSC 8
/// links and OSC 52 clipboard writes. Autowrap is off: text past the last
/// column is dropped. Anything else is skipped.
nonisolated final class Grid {
    private(set) var cols: Int
    private(set) var rows: Int

    /// One cell's text ("" for the right half of a wide character).
    private var text: [String]
    private var style: [Int]
    private var link: [String?]

    private(set) var cursorRow = 0
    private(set) var cursorCol = 0
    private(set) var cursorVisible = false

    /// Styles in use; a cell holds an index into this list.
    private var styles = [TermStyle()]
    private var styleIndex = [TermStyle(): 0]

    private var pen = TermStyle()
    private var penID = 0
    private var penLink: String?

    init(cols: Int, rows: Int) {
        self.cols = cols
        self.rows = rows
        text = Array(repeating: " ", count: cols * rows)
        style = Array(repeating: 0, count: cols * rows)
        link = Array(repeating: nil, count: cols * rows)
    }

    func resize(cols c: Int, rows r: Int) {
        if c == cols && r == rows { return }
        cols = c
        rows = r
        text = Array(repeating: " ", count: c * r)
        style = Array(repeating: 0, count: c * r)
        link = Array(repeating: nil, count: c * r)
        cursorRow = 0
        cursorCol = 0
    }

    func text(_ row: Int, _ col: Int) -> String { text[row * cols + col] }
    func style(_ row: Int, _ col: Int) -> TermStyle { styles[style[row * cols + col]] }
    func link(_ row: Int, _ col: Int) -> String? { link[row * cols + col] }

    /// A row as plain text, wide characters once.
    func rowText(_ row: Int) -> String { (0..<cols).map { text[row * cols + $0] }.joined() }

    private func clear() {
        for i in text.indices {
            text[i] = " "
            style[i] = 0
            link[i] = nil
        }
    }

    func feed(_ data: String) {
        let s = Array(data.unicodeScalars)
        var i = 0
        let n = s.count
        while i < n {
            let ch = s[i]
            if ch == "\u{1B}" && i + 1 < n && s[i + 1] == "[" {
                i = csi(s, i + 2)
            } else if ch == "\u{1B}" && i + 1 < n && s[i + 1] == "]" {
                i = osc(s, i + 2)
            } else if ch == "\u{1B}" {
                i += 2
            } else if ch == "\r" {
                cursorCol = 0
                i += 1
            } else if ch == "\n" {
                if cursorRow < rows - 1 { cursorRow += 1 }
                i += 1
            } else if ch.value < 0x20 {
                i += 1
            } else {
                // One grapheme: a code point plus any zero-width ones.
                var end = i + 1
                while end < n && s[end] != "\u{1B}" && CharWidth.of(s[end].value) == 0 { end += 1 }
                var g = String.UnicodeScalarView()
                g.append(contentsOf: s[i..<end])
                put(String(g), max(1, CharWidth.of(ch.value)))
                i = end
            }
        }
    }

    private func put(_ s: String, _ width: Int) {
        guard (0..<rows).contains(cursorRow), cursorCol < cols else { return }
        let at = cursorRow * cols + cursorCol
        text[at] = s
        style[at] = penID
        link[at] = penLink
        if width == 2 && cursorCol + 1 < cols {
            text[at + 1] = ""
            style[at + 1] = penID
            link[at + 1] = penLink
        }
        cursorCol += width
    }

    /// Parses a CSI sequence starting after "ESC [" and returns the next index.
    private func csi(_ s: [Unicode.Scalar], _ start: Int) -> Int {
        var i = start
        let priv = i < s.count && s[i] == "?"
        if priv { i += 1 }
        let paramStart = i
        while i < s.count && (("0"..."9").contains(s[i]) || s[i] == ";" || s[i] == ":") { i += 1 }
        var params = String.UnicodeScalarView()
        params.append(contentsOf: s[paramStart..<i])
        let p = String(params)
        // Intermediate bytes (e.g. the space in "CSI 2 SP q").
        while i < s.count && (" "..."/").contains(s[i]) { i += 1 }
        guard i < s.count else { return i }
        let final = s[i]
        if priv && (final == "h" || final == "l") {
            if p.split(separator: ";").contains("25") { cursorVisible = final == "h" }
        } else if final == "H" || final == "f" {
            let parts = p.split(separator: ";", omittingEmptySubsequences: false)
            let r = parts.count > 0 ? Int(parts[0]) ?? 1 : 1
            let c = parts.count > 1 ? Int(parts[1]) ?? 1 : 1
            cursorRow = min(max(r - 1, 0), rows - 1)
            cursorCol = min(max(c - 1, 0), cols - 1)
        } else if final == "J" && (p == "2" || p == "3") {
            clear()
        } else if final == "K" {
            eraseLine(p)
        } else if final == "m" {
            sgr(p)
        }
        return i + 1
    }

    private func eraseLine(_ p: String) {
        let from = p == "1" || p == "2" ? 0 : cursorCol
        let to = min(p == "1" ? cursorCol : cols - 1, cols - 1)
        guard from <= to, (0..<rows).contains(cursorRow) else { return }
        for c in from...to {
            let at = cursorRow * cols + c
            text[at] = " "
            style[at] = penID
            link[at] = nil
        }
    }

    /// Parses an OSC sequence after "ESC ]", up to BEL or ST.
    private func osc(_ s: [Unicode.Scalar], _ start: Int) -> Int {
        var i = start
        while i < s.count {
            if s[i] == "\u{07}" { break }
            if s[i] == "\u{1B}" && i + 1 < s.count && s[i + 1] == "\\" { break }
            i += 1
        }
        var body = String.UnicodeScalarView()
        body.append(contentsOf: s[start..<i])
        let b = String(body)
        if b.hasPrefix("8;") {
            // "8;params;uri"
            let uri = b.split(separator: ";", maxSplits: 2, omittingEmptySubsequences: false).dropFirst(2).first.map(String.init) ?? ""
            penLink = uri.isEmpty ? nil : uri
        }
        return i < s.count && s[i] == "\u{1B}" ? i + 2 : i + 1
    }

    private func sgr(_ params: String) {
        let p = params.isEmpty ? ["0"] : params.split(separator: ";", omittingEmptySubsequences: false).map(String.init)
        var st = pen
        var k = 0
        while k < p.count {
            let part = p[k]
            // "4:3" and the like: underline styles.
            let code = Int(part.split(separator: ":").first ?? "") ?? 0
            switch code {
            case 0: st = TermStyle()
            case 1: st.bold = true
            case 2: st.dim = true
            case 3: st.italic = true
            case 4: st.underline = !part.hasSuffix(":0")
            case 7: st.inverse = true
            case 8: st.hidden = true
            case 9: st.strike = true
            case 22: st.bold = false; st.dim = false
            case 23: st.italic = false
            case 24: st.underline = false
            case 27: st.inverse = false
            case 30...37: st.fg = TermColor.indexed(code - 30)
            case 90...97: st.fg = TermColor.indexed(code - 90 + 8)
            case 39: st.fg = TermColor.default
            case 40...47: st.bg = TermColor.indexed(code - 40)
            case 100...107: st.bg = TermColor.indexed(code - 100 + 8)
            case 49: st.bg = TermColor.default
            case 38, 48:
                let mode = k + 1 < p.count ? Int(p[k + 1]) : nil
                var c: Int?
                if mode == 5 {
                    c = k + 2 < p.count ? Int(p[k + 2]).map(TermColor.indexed) : nil
                    k += 2
                } else if mode == 2 {
                    func at(_ j: Int) -> Int { j < p.count ? Int(p[j]) ?? 0 : 0 }
                    c = TermColor.rgb(at(k + 2), at(k + 3), at(k + 4))
                    k += 4
                }
                if let c { if code == 38 { st.fg = c } else { st.bg = c } }
            default: break
            }
            k += 1
        }
        pen = st
        if let id = styleIndex[st] {
            penID = id
        } else {
            styles.append(st)
            penID = styles.count - 1
            styleIndex[st] = penID
        }
    }
}

/// A cell's look. Colours are TermColor values.
nonisolated struct TermStyle: Hashable {
    var fg = TermColor.default
    var bg = TermColor.default
    var bold = false
    var dim = false
    var italic = false
    var underline = false
    var inverse = false
    var hidden = false
    var strike = false
}

/// Terminal colours packed in an Int: `default`, an xterm palette index
/// (0–255), or 0xRRGGBB with the RGB flag.
nonisolated enum TermColor {
    static let `default` = -1
    private static let rgbFlag = 0x1000000

    static func indexed(_ i: Int) -> Int { min(max(i, 0), 255) }

    static func rgb(_ r: Int, _ g: Int, _ b: Int) -> Int {
        func c(_ v: Int) -> Int { min(max(v, 0), 255) }
        return rgbFlag | c(r) << 16 | c(g) << 8 | c(b)
    }

    /// 0xRRGGBB for a palette or RGB colour; nil for `default`.
    static func toRGB(_ c: Int) -> UInt32? {
        if c == `default` { return nil }
        if c & rgbFlag != 0 { return UInt32(c & 0xFFFFFF) }
        return palette(c)
    }

    private static let base16: [UInt32] = [
        0x000000, 0xCD3131, 0x0DBC79, 0xE5E510, 0x2472C8, 0xBC3FBC, 0x11A8CD, 0xE5E5E5,
        0x666666, 0xF14C4C, 0x23D18B, 0xF5F543, 0x3B8EEA, 0xD670D6, 0x29B8DB, 0xFFFFFF,
    ]

    private static func palette(_ i: Int) -> UInt32 {
        if i < 16 { return base16[i] }
        if i < 232 {
            let n = i - 16
            let steps: [UInt32] = [0, 95, 135, 175, 215, 255]
            return steps[n / 36] << 16 | steps[n / 6 % 6] << 8 | steps[n % 6]
        }
        let v = UInt32(8 + (i - 232) * 10)
        return v << 16 | v << 8 | v
    }
}
