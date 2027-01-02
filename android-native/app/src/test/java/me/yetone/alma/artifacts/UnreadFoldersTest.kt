package me.yetone.alma.artifacts

import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import me.yetone.alma.networking.ApiError
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException

/** A big project: the computer's tree stops short and marks the folders it
 *  didn't read `partial` (GitHub: #1862). iOS: UnreadFoldersTests.swift. */
@OptIn(ExperimentalCoroutinesApi::class)
class UnreadFoldersTest {
    private fun nodes(json: String): List<FileNode> =
        FileNode.sorted((JsonValue.parse(json)?.array ?: emptyList()).mapNotNull { FileNode.from(it) })

    private val tree = nodes(
        """
        [{"name": "docs", "path": "docs", "type": "directory", "children": []},
         {"name": "src", "path": "src", "type": "directory", "partial": true, "children": []},
         {"name": "a.md", "path": "a.md", "type": "file"}]
        """,
    )
    private val src = nodes(
        """
        [{"name": "app", "path": "src\\app", "type": "directory", "partial": true, "children": []},
         {"name": "main.ts", "path": "src\\main.ts", "type": "file", "size": 7}]
        """,
    )

    @Test fun anUnreadFolderIsReadAsItOpensAndNeverLooksEmpty() = runTest {
        val f = UnreadFolders()
        assertTrue("an empty folder is what the tree says", f.isLoaded("docs", tree))
        assertFalse("an unread folder waits", f.isLoaded("src", tree))

        f.load("docs", tree) { error("the tree already holds docs") }
        f.load("src", tree) { src }
        assertTrue(f.isLoaded("src", tree))
        assertEquals(listOf("src/app", "src/main.ts"), f.children("src", tree).map { it.path })
        assertEquals(7, f.node("src/main.ts", tree)?.size)

        // One further down, known only from the folder that was read.
        assertFalse(f.isLoaded("src/app", tree))
        f.load("src/app", tree) { nodes("""[{"name": "x.ts", "path": "src/app/x.ts", "type": "file"}]""") }
        assertEquals(listOf("x.ts"), f.children("src/app", tree).map { it.name })
        f.load("src/app", tree) { error("read once") }
    }

    @Test fun aFailedReadSaysSoAndCanBeTriedAgain() = runTest {
        val f = UnreadFolders()
        f.load("src", tree) { throw IOException("down") }
        assertTrue(f.isLoaded("src", tree))
        assertEquals("down", f.error("src", tree))
        f.retry("src")
        assertFalse(f.isLoaded("src", tree))
        f.load("src", tree) { src }
        assertNull(f.error("src", tree))

        // What was read stays when a later read fails, unless it is gone.
        f.refresh()
        f.load("src", tree) { throw IOException("down") }
        assertNull(f.error("src", tree))
        assertEquals(2, f.children("src", tree).size)
        f.refresh()
        f.load("src", tree) { throw ApiError(404, "Folder not found") }
        assertEquals("Folder not found", f.error("src", tree))
    }

    @Test fun aChangeInAFolderReadsItAgainOnce() = runTest {
        val f = UnreadFolders()
        f.load("src", tree) { src }
        val before = f.generation
        f.changed("docs/new.md", this)
        advanceUntilIdle()
        assertEquals("nothing kept there", before, f.generation)

        f.changed("src/new.ts", this)
        f.changed("src/more.ts", this)
        advanceUntilIdle()
        assertEquals(before + 1, f.generation)
        f.load("src", tree) { src.drop(1) }
        assertEquals(listOf("main.ts"), f.children("src", tree).map { it.name })

        f.changed("", this)
        advanceUntilIdle()
        assertEquals("a flood of changes", before + 2, f.generation)
    }

    @Test fun anOlderAnswerDoesNotReplaceANewerOne() = runTest {
        val f = UnreadFolders()
        f.load("src", tree) { f.reset(); src }
        assertFalse("read for another project", f.isLoaded("src", tree))
    }
}
