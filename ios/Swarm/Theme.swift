import SwiftUI

/// Swarm's palette (brand/README.md) and type.
extension Color {
    static let bg = Color(hex: 0x0e0f13)
    static let panel = Color(hex: 0x17191f)
    static let line = Color(hex: 0x2a2e37)
    static let text = Color(hex: 0xe8eaee)
    static let ink = Color(hex: 0xf1f2f4)
    static let muted = Color(hex: 0xa3a9b3)
    static let accent = Color(hex: 0xf2b33d) // honey
    static let onAccent = Color(hex: 0x0e0f13)
    static let err = Color(hex: 0xe5677f)
    static let tile = Color(hex: 0x1f242c) // behind a logo
    static let on = Color(hex: 0x4cc38a) // a channel someone broadcasts now

    init(hex: UInt32) {
        self.init(red: Double(hex >> 16 & 0xff) / 255, green: Double(hex >> 8 & 0xff) / 255, blue: Double(hex & 0xff) / 255)
    }
}

extension Font {
    /// Outfit at a Dynamic Type style, so it follows the viewer's text size.
    static func outfit(_ style: TextStyle, _ weight: Weight = .regular) -> Font {
        let name = switch weight {
        case .bold, .heavy, .black: "Outfit-Bold"
        case .semibold, .medium: "Outfit-SemiBold"
        default: "Outfit-Regular"
        }
        // The size at the default text size: relativeTo scales it to the viewer's,
        // once (the viewer's own size here would scale twice).
        let base = UIFont.preferredFont(forTextStyle: style.uiKit,
                                        compatibleWith: UITraitCollection(preferredContentSizeCategory: .large)).pointSize
        return .custom(name, size: base, relativeTo: style)
    }
}

private extension Font.TextStyle {
    var uiKit: UIFont.TextStyle {
        switch self {
        case .largeTitle: .largeTitle
        case .title: .title1
        case .title2: .title2
        case .title3: .title3
        case .headline: .headline
        case .subheadline: .subheadline
        case .callout: .callout
        case .footnote: .footnote
        case .caption: .caption1
        case .caption2: .caption2
        default: .body
        }
    }
}

/// The logotype: "swarm" in bold, lower case.
struct Wordmark: View {
    var body: some View {
        Text("swarm").font(.outfit(.largeTitle, .bold)).foregroundColor(.ink)
            .accessibilityLabel("Swarm")
    }
}

/// The site's primary button: accent fill, dark label.
struct AccentButton: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.outfit(.body, .semibold))
            .foregroundStyle(Color.onAccent)
            .frame(maxWidth: .infinity, minHeight: 48)
            .background(Color.accent.opacity(configuration.isPressed ? 0.8 : 1), in: RoundedRectangle(cornerRadius: 8))
    }
}
