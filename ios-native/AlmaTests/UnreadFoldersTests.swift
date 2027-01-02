import XCTest
@testable import Alma

/// A big project: the computer's tree stops short and marks the folders it
/// didn't read `partial` (GitHub: #1862).
@MainActor
final class UnreadFoldersTests: XCTestCase {
    private func nodes(_ json: String) -> [FileNode] {
        FileNode.sorted((JSONValue.parse(json)?.array ?? []).compactMap(FileNode.init))
    }

    private lazy var tree = nodes(#"""
    [{"name": "docs", "path": "docs", "type": "directory", "children": []},
     {"name": "src", "path": "src", "type": "directory", "partial": true, "children": []},
     {"name": "a.md", "path": "a.md", "type": "file"}]
    """#)
    private lazy var src = nodes(#"""
    [{"name": "app", "path": "src\\app", "type": "directory", "partial": true, "children": []},
     {"name": "main.ts", "path": "src\\main.ts", "type": "file", "size": 7}]
    """#)

    func testAnUnreadFolderIsReadAsItOpensAndNeverLooksEmpty() async {
        let f = UnreadFolders()
        XCTAssertTrue(f.isLoaded("docs", in: tree), "an empty folder is what the tree says")
        XCTAssertFalse(f.isLoaded("src", in: tree), "an unread folder waits")

        await f.load("docs", in: tree) { XCTFail("the tree already holds docs"); return [] }
        await f.load("src", in: tree) { self.src }
        XCTAssertTrue(f.isLoaded("src", in: tree))
        XCTAssertEqual(f.children(of: "src", in: tree).map(\.path), ["src/app", "src/main.ts"])
        XCTAssertEqual(f.node(at: "src/main.ts", in: tree)?.size, 7)

        // One further down, known only from the folder that was read.
        XCTAssertFalse(f.isLoaded("src/app", in: tree))
        await f.load("src/app", in: tree) { self.nodes(#"[{"name": "x.ts", "path": "src/app/x.ts", "type": "file"}]"#) }
        XCTAssertEqual(f.children(of: "src/app", in: tree).map(\.name), ["x.ts"])
        await f.load("src/app", in: tree) { XCTFail("read once"); return [] }
    }

    func testAFailedReadSaysSoAndCanBeTriedAgain() async {
        let f = UnreadFolders()
        await f.load("src", in: tree) { throw APIError(status: 500, message: "down") }
        XCTAssertTrue(f.isLoaded("src", in: tree))
        XCTAssertNotNil(f.error("src", in: tree))
        f.retry("src")
        XCTAssertFalse(f.isLoaded("src", in: tree))
        await f.load("src", in: tree) { self.src }
        XCTAssertNil(f.error("src", in: tree))

        // What was read stays when a later read fails, unless it is gone.
        f.refresh()
        await f.load("src", in: tree) { throw APIError(status: 500, message: "down") }
        XCTAssertNil(f.error("src", in: tree))
        XCTAssertEqual(f.children(of: "src", in: tree).count, 2)
        f.refresh()
        await f.load("src", in: tree) { throw APIError(status: 404, message: "Folder not found") }
        XCTAssertNotNil(f.error("src", in: tree))
    }

    func testAChangeInAFolderReadsItAgainOnce() async throws {
        let f = UnreadFolders()
        await f.load("src", in: tree) { self.src }
        let before = f.generation
        f.changed("docs/new.md")
        f.changed("src/new.ts")
        f.changed("src/more.ts")
        try await Task.sleep(for: .seconds(1))
        XCTAssertEqual(f.generation, before + 1)
        await f.load("src", in: tree) { Array(self.src.dropFirst()) }
        XCTAssertEqual(f.children(of: "src", in: tree).map(\.name), ["main.ts"])
        f.changed("")
        try await Task.sleep(for: .seconds(1))
        XCTAssertEqual(f.generation, before + 2, "a flood of changes")
    }

    func testAnOlderAnswerDoesNotReplaceANewerOne() async {
        let f = UnreadFolders()
        await f.load("src", in: tree) { f.reset(); return self.src }
        XCTAssertFalse(f.isLoaded("src", in: tree), "read for another project")
    }
}
