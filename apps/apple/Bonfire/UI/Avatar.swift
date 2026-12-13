import SwiftUI

/// A session's face (docs/layout.md §5). In task mode: the task's emoji,
/// or the project's face until there is one, with who does it in the
/// corner (the persona's picture, else the agent's glyph). In persona mode:
/// the persona's picture, else its family's initial, with the emoji (else
/// the project's face) in the corner. The state is never drawn here: the
/// row's dot says it.
struct SessionAvatar: View {
    let project: String
    /// What the task is about, picked by an agent or the user.
    var emoji = ""
    let agent: String
    /// The session's model ("claude-opus-5-5[1m]"): whose persona it is.
    var model = ""
    /// The picture the user imported for the model's family.
    var persona: Image?
    /// The picture of the session's repository (docs/protocol.md §5.4).
    var repoFace: Image?
    var mode = AvatarMode.task
    var size: CGFloat = 40

    var body: some View {
        let corner = size * 0.44
        large
            .frame(width: size, height: size)
            .overlay(alignment: .bottomTrailing) {
                small
                    .frame(width: corner, height: corner)
                    .background(Color(uiColor: .secondarySystemGroupedBackground), in: .circle)
                    .overlay { Circle().strokeBorder(Color(uiColor: .separator), lineWidth: 0.5) }
                    .offset(x: corner * 0.22, y: corner * 0.22)
            }
            .padding(.trailing, corner * 0.22)
            .padding(.bottom, corner * 0.22)
            .motion(Motion.snappy, value: emoji)
            .accessibilityHidden(true)
    }

    @ViewBuilder private var large: some View {
        switch mode {
        case .task:
            if emoji.isEmpty {
                ProjectAvatar(name: project, face: repoFace, size: size)
            } else {
                EmojiTile(emoji: emoji, tint: projectColor(project), size: size)
            }
        case .persona:
            if let persona {
                PersonaCircle(image: persona)
            } else {
                FamilyCircle(label: PersonaFamilies.label(model: model, agent: agent), size: size)
            }
        }
    }

    @ViewBuilder private var small: some View {
        switch mode {
        case .task:
            if let persona {
                // Small, the picture alone may not say whose it is: its
                // family's colour around it does.
                PersonaCircle(image: persona,
                              ring: PersonaFamilies.color(PersonaFamilies.family(model: model, agent: agent)))
            } else {
                AgentGlyph(agent: agent)
            }
        case .persona:
            if emoji.isEmpty {
                // Many sessions of one family: the project tells them apart.
                ProjectAvatar(name: project, face: repoFace, size: size * 0.44, round: true)
            } else {
                Text(emoji).font(.system(size: size * 0.26))
            }
        }
    }
}

/// A session's face as the app shows it: with its hub's persona pictures
/// (else another hub's), in the mode chosen on this device
/// (docs/layout.md §5).
struct SessionFace: View {
    let hubId: String
    let session: SessionSummary
    /// Its project's name; "" for none.
    let project: String
    var size: CGFloat = 40

    @Environment(Personas.self) private var personas: Personas?
    @Environment(RepoFaces.self) private var faces: RepoFaces?
    @AppStorage(AvatarMode.key) private var mode = AvatarMode.task

    var body: some View {
        let s = session
        SessionAvatar(project: projectTitle(project), emoji: s.emoji, agent: s.agent, model: s.model,
                      persona: personas?.image(for: s, hubId: hubId).map { Image(uiImage: $0) },
                      repoFace: faces?.image(hubId: hubId, session: s).map { Image(uiImage: $0) },
                      mode: mode, size: size)
    }
}

/// A persona's picture, round.
struct PersonaCircle: View {
    let image: Image
    /// A ring in this colour (a small badge's family); none: a hairline.
    var ring: Color?

    var body: some View {
        Color.clear
            .overlay { image.resizable().scaledToFill() }
            .clipShape(.circle)
            .overlay {
                if let ring {
                    Circle().strokeBorder(ring, lineWidth: 1.5)
                } else {
                    Circle().strokeBorder(Color(uiColor: .separator), lineWidth: 0.5)
                }
            }
    }
}

/// A family with no picture: its initial on a circle.
struct FamilyCircle: View {
    /// "Claude", "GPT", or a model's own name.
    let label: String
    var size: CGFloat = 40

    var body: some View {
        Circle().fill(projectColor(label))
            .overlay { Monogram(text: monogram(label), size: size) }
            .frame(width: size, height: size)
    }
}

/// A project's face (docs/layout.md §5): its repository's picture on
/// white, so that a transparent icon shows in the dark too; else a folder
/// on a tile coloured by its name. Not its first letter: the name beside
/// it says that already.
struct ProjectAvatar: View {
    let name: String
    var face: Image?
    var size: CGFloat = 40
    /// A circle, as a badge; else a rounded square.
    var round = false

    var body: some View {
        let shape = round ? AnyShape(.circle) : AnyShape(.rect(cornerRadius: size * 0.28, style: .continuous))
        ZStack {
            if let face {
                Color.white
                    .overlay { face.resizable().scaledToFill() }
                    .clipShape(shape)
                    .overlay { shape.stroke(Color(uiColor: .separator), lineWidth: 0.5) }
            } else {
                shape.fill(projectColor(name))
                    .overlay {
                        Image(systemName: "folder.fill")
                            .resizable()
                            .scaledToFit()
                            .frame(width: size * 0.44, height: size * 0.44)
                            .foregroundStyle(.white)
                    }
            }
        }
        .frame(width: size, height: size)
        .motion(Motion.easeOut(Motion.fast), value: face != nil)
        .accessibilityHidden(true)
    }
}

/// A project's face as the app shows it: the picture of its latest session
/// that has one (Project.face).
struct ProjectFace: View {
    let project: Project
    var size: CGFloat = 40

    @Environment(RepoFaces.self) private var faces: RepoFaces?

    var body: some View {
        ProjectAvatar(name: projectTitle(project.name),
                      face: faces?.image(project.face).map { Image(uiImage: $0) }, size: size)
    }
}

private struct Monogram: View {
    let text: String
    let size: CGFloat

    var body: some View {
        Text(text)
            .font(.system(size: size * 0.46, weight: .semibold, design: .rounded))
            .foregroundStyle(.white)
            .minimumScaleFactor(0.5)
            .lineLimit(1)
    }
}

/// An emoji on a light tile of the project's colour.
private struct EmojiTile: View {
    let emoji: String
    let tint: Color
    let size: CGFloat

    var body: some View {
        RoundedRectangle(cornerRadius: size * 0.28, style: .continuous)
            .fill(tint.opacity(0.16))
            .overlay { Text(emoji).font(.system(size: size * 0.56)) }
    }
}

/// The agent's sign: Claude ✳, Codex >_, Pi π.
struct AgentGlyph: View {
    let agent: String

    var body: some View {
        GeometryReader { g in
            let s = g.size.width
            Group {
                switch agent {
                // Drawn: as a character it may come from the emoji font, a
                // green square (docs/ui-guidelines.md 1.10), as on Android.
                case "claude": Asterisk().stroke(.primary, style: StrokeStyle(lineWidth: s * 0.09, lineCap: .round))
                    .frame(width: s * 0.5, height: s * 0.5)
                case "codex": Text(">_").font(.system(size: s * 0.46, weight: .heavy, design: .monospaced)).kerning(-0.5)
                case "pi": Text("π").font(.system(size: s * 0.66, weight: .semibold, design: .serif))
                default: Text(agentLabel(agent).prefix(1).uppercased()).font(.system(size: s * 0.56, weight: .bold, design: .rounded))
                }
            }
            .foregroundStyle(.primary)
            .frame(width: s, height: s)
        }
    }
}

/// Framed monochrome agent mark inside a sunken 16 pt circle with a hairline ring
/// (phone-src.html `.ag`, React `AgentCircle` / `AgentMark`, docs/layout.md 14.1, 14.2).
struct AgentMarkBadge: View {
    let agent: String
    var size: CGFloat = 16
    var foreground: Color = .textSecondary

    @Environment(\.displayScale) private var displayScale

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        AgentGlyph(agent: agent)
            .frame(width: size, height: size)
            .foregroundStyle(foreground)
            .background(Color.sunken, in: Circle())
            .overlay {
                Circle().strokeBorder(Color.lineStrong, lineWidth: hairline)
            }
    }
}

/// Claude's eight-spoked asterisk: four strokes through the middle.
nonisolated struct Asterisk: Shape {
    func path(in rect: CGRect) -> Path {
        var p = Path()
        let c = CGPoint(x: rect.midX, y: rect.midY)
        let r = min(rect.width, rect.height) / 2
        for i in 0..<4 {
            let a = Double.pi * Double(i) / 4
            let d = CGPoint(x: cos(a) * r, y: sin(a) * r)
            p.move(to: CGPoint(x: c.x - d.x, y: c.y - d.y))
            p.addLine(to: CGPoint(x: c.x + d.x, y: c.y + d.y))
        }
        return p
    }
}

// MARK: - Monogram and colour

/// The letter a name shows on a circle (a model family without a
/// picture): its first letter or digit, upper case ("篝火" → "篝"); "#"
/// when it has none. Letters and
/// digits as Android counts them (Character.isLetterOrDigit), so both
/// apps show the same.
func monogram(_ name: String) -> String {
    for u in name.unicodeScalars {
        switch u.properties.generalCategory {
        case .uppercaseLetter, .lowercaseLetter, .titlecaseLetter, .modifierLetter, .otherLetter, .decimalNumber:
            return String(u).uppercased()
        default:
            continue
        }
    }
    return "#"
}

/// The project tiles' colours (docs/design-system.md 4.1, apps/web/src/styles/tokens.css):
/// softer low-chroma washes carrying white folder glyphs (>= 3:1), identical to web
/// in both light and dark modes so a project has one colour on every platform.
let projectPalette: [UInt32] = [
    0x4B6B94, 0x3B7A80, 0x4B6480, 0x5B5994, 0x70598F,
    0x875679, 0x965664, 0x80615A, 0x4B7561, 0x5F6678,
]

let projectPaletteDark: [UInt32] = [
    0x3D587A, 0x30656A, 0x3D526A, 0x4B497B, 0x5D4977,
    0x724766, 0x804754, 0x6D514B, 0x3E6251, 0x505666,
]

/// A name's place in the palette: FNV-1a (32 bits) over the UTF-8 bytes of
/// the name trimmed and lower-cased, the same on every launch, device and
/// platform.
func paletteIndex(_ name: String) -> Int {
    var h: UInt32 = 0x811C_9DC5
    for b in name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased().utf8 {
        h ^= UInt32(b)
        h = h &* 0x0100_0193
    }
    return Int(h % UInt32(projectPalette.count))
}

func projectColor(_ name: String) -> Color {
    let i = paletteIndex(name)
    return Color(light: projectPalette[i], dark: projectPaletteDark[i])
}
