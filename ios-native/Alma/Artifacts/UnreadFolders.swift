import Foundation
import Observation

/// The folders of a big project the computer's tree stopped short of. It
/// sends up to 20,000 entries and marks each folder it didn't read to the
/// end `partial`; that folder is read by itself as it opens and kept here by
/// path. Without this it showed as an empty folder (GitHub: #1862).
@MainActor @Observable
final class UnreadFolders {
    private var kept: [String: [FileNode]] = [:]
    private var errors: [String: String] = [:]
    /// Kept folders to read again: something changed in them since.
    @ObservationIgnored private var stale = Set<String>()
    @ObservationIgnored private var bump: Task<Void, Never>?
    /// Bumped when kept folders went stale, so the one on screen reads again.
    private(set) var generation = 0

    func node(at path: String, in files: [FileNode]) -> FileNode? {
        FileNode.find(path, in: files) ?? kept[Self.parent(path)]?.first { $0.path == path }
    }

    /// Whether the tree doesn't say what is in `folder`.
    func isUnread(_ folder: String, in files: [FileNode]) -> Bool {
        guard !folder.isEmpty else { return false }
        if let n = node(at: folder, in: files) { return n.isDirectory && n.partial }
        return isUnread(Self.parent(folder), in: files)
    }

    func children(of folder: String, in files: [FileNode]) -> [FileNode] {
        if isUnread(folder, in: files), let nodes = kept[folder] { return nodes }
        return node(at: folder, in: files)?.children ?? []
    }

    /// Whether `folder` has something to show: its entries or its error.
    func isLoaded(_ folder: String, in files: [FileNode]) -> Bool {
        kept[folder] != nil || errors[folder] != nil || !isUnread(folder, in: files)
    }

    func error(_ folder: String, in files: [FileNode]) -> String? {
        isUnread(folder, in: files) ? errors[folder] : nil
    }

    /// Reads `folder` if the tree doesn't hold it and it isn't kept fresh.
    func load(_ folder: String, in files: [FileNode], read: @MainActor () async throws -> [FileNode]) async {
        guard isUnread(folder, in: files), kept[folder] == nil || stale.contains(folder) else { return }
        let asOf = generation
        stale.remove(folder)
        do {
            let nodes = try await read()
            // Changed again, or another project by now: the newer read wins.
            guard asOf == generation else { return }
            if kept[folder] != nodes { kept[folder] = nodes }
            errors[folder] = nil
        } catch {
            guard asOf == generation else { return }
            if error.isCancellation {
                if kept[folder] != nil { stale.insert(folder) }
                return
            }
            // Kept entries outlive a read that failed, unless the folder is gone.
            guard kept[folder] == nil || (error as? APIError)?.status == 404 else { return }
            kept[folder] = nil
            errors[folder] = error.localizedDescription
        }
    }

    func retry(_ folder: String) { errors[folder] = nil }

    /// The whole tree was asked for anew (pull to refresh, hidden files).
    func refresh() {
        bump?.cancel()
        bump = nil
        stale = Set(kept.keys)
        errors = [:]
        generation += 1
    }

    /// `path` changed on the computer; "" is a flood of changes anywhere.
    /// Several at once make one new read.
    func changed(_ path: String) {
        let hit = path.isEmpty ? Array(kept.keys) : [Self.parent(path)].filter { kept[$0] != nil }
        guard !hit.isEmpty else { return }
        stale.formUnion(hit)
        guard bump == nil else { return }
        bump = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(400))
            guard let self, !Task.isCancelled else { return }
            bump = nil
            generation += 1
        }
    }

    /// Another project.
    func reset() {
        bump?.cancel()
        bump = nil
        kept = [:]
        errors = [:]
        stale = []
        generation += 1
    }

    private static func parent(_ path: String) -> String {
        path.lastIndex(of: "/").map { String(path[..<$0]) } ?? ""
    }
}
