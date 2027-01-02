import NaturalLanguage
import SwiftUI
import Translation

// The session belongs to this view. Detaching it cancels any pending system prompt or translation.
private struct TranslationView: View {
    let text: String
    let target: Locale.Language
    let completion: (NSString?) -> Void

    var body: some View {
        Color.clear.translationTask(source: nil, target: target) { session in
            do {
                let translated = try await session.translate(text).targetText
                if !Task.isCancelled { completion(translated as NSString) }
            } catch {
                if !Task.isCancelled { completion(nil) }
            }
        }
    }
}

@MainActor
@_cdecl("RSTranslateText")
func translateText(_ parent: NSView, _ input: NSString, _ target: NSString?,
                   _ completion: @escaping @convention(block) (NSString?) -> Void) -> NSView {
    let text = input as String
    let language: String
    if let target {
        language = target as String
    } else {
        let source = NLLanguageRecognizer.dominantLanguage(for: text)
        language = source?.rawValue.hasPrefix("zh") == true ? "en" : "zh-Hans"
    }
    let view = TranslationView(text: text, target: Locale.Language(identifier: language)) { result in
        DispatchQueue.main.async { completion(result) }
    }
    let host = NSHostingView(rootView: view)
    host.frame = NSRect(x: parent.bounds.midX, y: parent.bounds.midY, width: 1, height: 1)
    parent.addSubview(host)
    return host
}
