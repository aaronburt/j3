package dev.aaronburt.jammy.chat

/** One row of a chat as it is drawn. [at] is the index of its first item, which never moves. */
sealed interface ChatRow {
    val at: Int

    data class Said(override val at: Int, val item: ChatItem) : ChatRow

    /** Tool calls made one after another, shown as one line. [waiting] while one needs an answer. */
    data class Steps(override val at: Int, val tools: List<ChatItem.Tool>, val waiting: Boolean = false) : ChatRow

    /** An answered approval with no step of its own to show the answer. */
    data class Answered(override val at: Int, val approval: ChatItem.Approval) : ChatRow
}

/**
 * Approvals still waiting are left out: the chat asks about them where the
 * composer is. The server gives an approval an id of its own, so it belongs to
 * the call just before it, if that is for the same tool.
 */
fun chatRows(items: List<ChatItem>): List<ChatRow> {
    val rows = mutableListOf<ChatRow>()
    var call: ChatItem.Tool? = null
    items.forEachIndexed { at, item ->
        when (item) {
            is ChatItem.Tool -> {
                call = item
                val last = rows.lastOrNull()
                if (last is ChatRow.Steps) rows[rows.lastIndex] = last.copy(tools = last.tools + item)
                else rows += ChatRow.Steps(at, listOf(item))
            }
            is ChatItem.Approval -> {
                val own = call?.name == item.tool
                if (item.decision == Decision.PENDING) {
                    val index = rows.indexOfLast { it is ChatRow.Steps }
                    if (own && index >= 0) rows[index] = (rows[index] as ChatRow.Steps).copy(waiting = true)
                } else if (!own) {
                    rows += ChatRow.Answered(at, item)
                }
            }
            // An answer to a card shows on the card.
            is ChatItem.User -> {
                if (item.answer == null) rows += ChatRow.Said(at, item)
            }
            else -> rows += ChatRow.Said(at, item)
        }
    }
    return rows
}

fun pendingApprovals(items: List<ChatItem>): List<ChatItem.Approval> =
    items.filterIsInstance<ChatItem.Approval>().filter { it.decision == Decision.PENDING }
