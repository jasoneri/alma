package me.yetone.alma.artifacts

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import me.yetone.alma.networking.ApiError
import me.yetone.alma.support.ErrorText

/**
 * The folders of a big project the computer's tree stopped short of. It
 * sends up to 20,000 entries and marks each folder it didn't read to the end
 * `partial`; that folder is read by itself as it opens and kept here by
 * path. Without this it showed as an empty folder (GitHub: #1862).
 * iOS: UnreadFolders.swift.
 */
class UnreadFolders {
    private val kept = mutableStateMapOf<String, List<FileNode>>()
    private val errors = mutableStateMapOf<String, String>()
    /** Kept folders to read again: something changed in them since. */
    private val stale = mutableSetOf<String>()
    private var bump: Job? = null

    /** Bumped when kept folders went stale, so the one on screen reads again. */
    var generation by mutableStateOf(0); private set

    fun node(path: String, files: List<FileNode>): FileNode? =
        FileNode.find(path, files) ?: kept[parent(path)]?.firstOrNull { it.path == path }

    /** Whether the tree doesn't say what is in [folder]. */
    fun isUnread(folder: String, files: List<FileNode>): Boolean {
        if (folder.isEmpty()) return false
        node(folder, files)?.let { return it.isDirectory && it.partial }
        return isUnread(parent(folder), files)
    }

    fun children(folder: String, files: List<FileNode>): List<FileNode> {
        if (isUnread(folder, files)) kept[folder]?.let { return it }
        return node(folder, files)?.children ?: emptyList()
    }

    /** Whether [folder] has something to show: its entries or its error. */
    fun isLoaded(folder: String, files: List<FileNode>): Boolean =
        kept.containsKey(folder) || errors.containsKey(folder) || !isUnread(folder, files)

    fun error(folder: String, files: List<FileNode>): String? =
        if (isUnread(folder, files)) errors[folder] else null

    /** Reads [folder] if the tree doesn't hold it and it isn't kept fresh. */
    suspend fun load(folder: String, files: List<FileNode>, read: suspend () -> List<FileNode>) {
        if (!isUnread(folder, files) || (kept.containsKey(folder) && folder !in stale)) return
        val asOf = generation
        stale.remove(folder)
        try {
            val nodes = read()
            // Changed again, or another project by now: the newer read wins.
            if (asOf != generation) return
            if (kept[folder] != nodes) kept[folder] = nodes
            errors.remove(folder)
        } catch (e: CancellationException) {
            if (asOf == generation && kept.containsKey(folder)) stale.add(folder)
            throw e
        } catch (e: Throwable) {
            if (asOf != generation) return
            // Kept entries outlive a read that failed, unless the folder is gone.
            if (kept.containsKey(folder) && (e as? ApiError)?.status != 404) return
            kept.remove(folder)
            errors[folder] = ErrorText.of(e, e.toString())
        }
    }

    fun retry(folder: String) { errors.remove(folder) }

    /** The whole tree was asked for anew (pull to refresh, hidden files). */
    fun refresh() {
        bump?.cancel()
        bump = null
        stale.addAll(kept.keys)
        errors.clear()
        generation++
    }

    /** [path] changed on the computer; "" is a flood of changes anywhere.
     *  Several at once make one new read. */
    fun changed(path: String, scope: CoroutineScope) {
        val hit = if (path.isEmpty()) kept.keys.toList() else listOf(parent(path)).filter { kept.containsKey(it) }
        if (hit.isEmpty()) return
        stale.addAll(hit)
        if (bump != null) return
        bump = scope.launch {
            delay(400)
            bump = null
            generation++
        }
    }

    /** Another project. */
    fun reset() {
        bump?.cancel()
        bump = null
        kept.clear()
        errors.clear()
        stale.clear()
        generation++
    }

    private fun parent(path: String): String = path.substringBeforeLast('/', "")
}
