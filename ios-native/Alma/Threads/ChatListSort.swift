import SwiftUI

/// How each card of the chat list orders its chats (X: @iamforu_). Pinned:
/// favorites first, then the newest. Recent: the newest first, favorites
/// or not. Manual order (Projects only): the order the chats were dragged
/// into on the computer, which is the computer's setting and synced with
/// it. Pinned and Recent are this phone's.
enum ChatListSort: String, CaseIterable, Sendable {
    case pinned, recent, manual

    static let projectsKey = "threads.sort.projects"
    static let gtdKey = "threads.sort.gtd"

    var label: String {
        switch self {
        case .pinned: String(localized: "Pinned")
        case .recent: String(localized: "Recent")
        case .manual: String(localized: "Manual order")
        }
    }

    var symbol: String {
        switch self {
        case .pinned: "star"
        case .recent: "clock"
        case .manual: "hand.draw"
        }
    }

    /// The Projects sort: the computer's manual order when it is set, else
    /// the phone's pick (Pinned until one is made, as before).
    static func projects(raw: String?, mac: ProjectThreadSort) -> ChatListSort {
        if mac == .manual { return .manual }
        return raw == ChatListSort.recent.rawValue ? .recent : .pinned
    }

    /// The GTD sort: Recent until one is picked, as before.
    static func gtd(raw: String?) -> ChatListSort {
        raw == ChatListSort.pinned.rawValue ? .pinned : .recent
    }
}

/// "Sort Chats" for a layout, as a submenu of a menu or a picker row in
/// Settings: its options with the one in use ticked.
struct ChatSortPicker: View {
    @AppEnvironment private var app
    let layout: ThreadsLayout
    /// Settings names the layout, and shows the order in words as its other
    /// rows do; a menu says what the submenu does.
    var title: String? = nil
    @AppStorage(ChatListSort.projectsKey) private var projectsRaw: String?
    @AppStorage(ChatListSort.gtdKey) private var gtdRaw: String?

    private var options: [ChatListSort] {
        // Manual order is the computer's drag order, which only projects have.
        layout == .projects && app.pairing != nil ? ChatListSort.allCases : [.pinned, .recent]
    }

    private var selection: Binding<ChatListSort> {
        Binding(get: {
            layout == .gtd ? ChatListSort.gtd(raw: gtdRaw) : ChatListSort.projects(raw: projectsRaw, mac: app.projectThreadSort)
        }, set: { new in
            Haptics.selection()
            if layout == .gtd { gtdRaw = new.rawValue; return }
            if new == .manual {
                if app.projectThreadSort != .manual { app.setProjectThreadSort(.manual) }
                return
            }
            projectsRaw = new.rawValue
            if app.projectThreadSort == .manual { app.setProjectThreadSort(.recent) }
        })
    }

    var body: some View {
        if let title {
            // The list's own style, whose value is grey as in the rows around it.
            Picker(title, selection: selection) {
                ForEach(options, id: \.self) { Text($0.label).tag($0) }
            }
        } else {
            Picker(selection: selection) {
                ForEach(options, id: \.self) { Label($0.label, systemImage: $0.symbol).tag($0) }
            } label: {
                Label("Sort Chats", systemImage: "arrow.up.arrow.down")
            }
            .pickerStyle(.menu)
        }
    }
}

/// Whether the chats at work, and those with a reply to read, stand over the
/// projects too. This phone's own, on until it is turned off.
enum OngoingOnTop {
    static let key = "threads.ongoingOnTop"
}

struct OngoingOnTopToggle: View {
    @AppStorage(OngoingOnTop.key) private var on = true

    var body: some View {
        Toggle(isOn: $on) { Label("Ongoing Chats on Top", systemImage: "arrow.up.to.line") }
    }
}

/// The chats under Ongoing in the order they came: a new one goes on top,
/// the others keep their places while their replies come in.
final class OngoingOrder {
    private(set) var ids: [String] = []

    func holds(_ id: String) -> Bool { ids.contains(id) }

    func arrange(_ now: [ChatThread], waiting: Set<String> = []) -> [ChatThread] {
        let byId = Dictionary(now.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        let had = Set(ids)
        let new = now.filter { !had.contains($0.id) }.sorted { a, b in
            let x = waiting.contains(a.id), y = waiting.contains(b.id)
            return x == y ? a.updatedAt > b.updatedAt : x
        }
        ids = new.map(\.id) + ids.filter { byId[$0] != nil }
        return ids.compactMap { byId[$0] }
    }
}
