package me.yetone.alma.threads

import me.yetone.alma.app.AppModel
import me.yetone.alma.chat.ChatThread
import me.yetone.alma.networking.ProjectThreadSort
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.sharedStateOf

/**
 * How the chats inside a Projects card or a GTD section sort (X: @iamforu_),
 * as iOS's ChatListSort: Pinned puts the starred ones first (a star pins a
 * chat in its place, as the desktop sidebar does), Recent goes by time
 * alone, and Projects also has Manual order, the order dragged on the
 * computer. Pinned and Recent are kept on the phone; Manual is the
 * computer's setting, synced with desktop.
 */
enum class ChatSort(val key: String, val label: String, val symbol: String) {
    Pinned("pinned", "Pinned", "star"),
    Recent("recent", "Recent", "clock"),
    Manual("manual", "Manual order", "line.3.horizontal");

    companion object {
        /** What each layout offers. Manual order is the computer's drag
         *  order, which only projects have, and only with a computer. */
        fun options(layout: ThreadsLayout, paired: Boolean = true): List<ChatSort> = when (layout) {
            ThreadsLayout.Projects -> if (paired) listOf(Pinned, Recent, Manual) else listOf(Pinned, Recent)
            ThreadsLayout.Gtd -> listOf(Pinned, Recent)
            ThreadsLayout.Recents, ThreadsLayout.Smart -> emptyList()
        }

        /** The Projects sort: the computer's manual order when it is set,
         *  else the phone's pick (Pinned until one is made, as before). */
        fun projects(raw: String?, mac: ProjectThreadSort): ChatSort = when {
            mac == ProjectThreadSort.Manual -> Manual
            raw == Recent.key -> Recent
            else -> Pinned
        }

        /** The GTD sort: Recent until one is picked, as before. */
        fun gtd(raw: String?): ChatSort = if (raw == Pinned.key) Pinned else Recent
    }
}

object ChatSortPrefs {
    const val PROJECTS = "threads.sort.projects"
    const val GTD = "threads.sort.gtd"

    private val projectsRaw by lazy { sharedStateOf(Defaults.string(PROJECTS)) }
    private val gtdRaw by lazy { sharedStateOf(Defaults.string(GTD)) }

    fun projects(app: AppModel): ChatSort = ChatSort.projects(projectsRaw.value, app.projectThreadSort)

    val gtd: ChatSort get() = ChatSort.gtd(gtdRaw.value)

    const val ONGOING_ON_TOP = "threads.ongoingOnTop"
    private val ongoingRaw by lazy { sharedStateOf(Defaults.string(ONGOING_ON_TOP)) }

    /** Whether the chats at work, and those with a reply to read, stand over
     *  the projects too. This phone's own, on until it is turned off. */
    var ongoingOnTop: Boolean
        get() = ongoingRaw.value != "off"
        set(on) { val v = if (on) "on" else "off"; ongoingRaw.value = v; Defaults.set(ONGOING_ON_TOP, v) }

    fun current(app: AppModel, layout: ThreadsLayout): ChatSort? = when (layout) {
        ThreadsLayout.Projects -> projects(app)
        ThreadsLayout.Gtd -> gtd
        ThreadsLayout.Recents, ThreadsLayout.Smart -> null
    }

    fun set(app: AppModel, layout: ThreadsLayout, sort: ChatSort) {
        when (layout) {
            ThreadsLayout.Projects -> {
                if (sort == ChatSort.Manual) {
                    if (app.projectThreadSort != ProjectThreadSort.Manual) app.setProjectThreadSort(ProjectThreadSort.Manual)
                    return
                }
                projectsRaw.value = sort.key
                Defaults.set(PROJECTS, sort.key)
                if (app.projectThreadSort == ProjectThreadSort.Manual) app.setProjectThreadSort(ProjectThreadSort.Recent)
            }
            ThreadsLayout.Gtd -> if (sort != ChatSort.Manual) {
                gtdRaw.value = sort.key
                Defaults.set(GTD, sort.key)
            }
            ThreadsLayout.Recents, ThreadsLayout.Smart -> {}
        }
    }
}

/** The chats under Ongoing in the order they came: a new one goes on top, the
 *  others keep their places while their replies come in. */
internal class OngoingOrder {
    var ids: List<String> = emptyList()
        private set

    fun arrange(now: List<ChatThread>, waiting: Set<String> = emptySet()): List<ChatThread> {
        val byId = now.associateBy { it.id }
        val had = ids.toHashSet()
        val new: List<ChatThread> = now.filter { it.id !in had }
            .sortedWith(compareByDescending<ChatThread> { it.id in waiting }.thenByDescending { it.updatedAt })
        ids = new.map { t -> t.id } + ids.filter { id -> byId.containsKey(id) }
        return ids.mapNotNull { byId[it] }
    }
}
