package dev.aaronburt.jammy

import dev.aaronburt.jammy.net.Goal
import dev.aaronburt.jammy.net.GoalStep
import dev.aaronburt.jammy.ui.goalDeadline
import dev.aaronburt.jammy.ui.goalHeadline
import dev.aaronburt.jammy.ui.goalNextCheck
import java.time.ZonedDateTime
import java.util.Locale
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class GoalDatesTest {
    private val now = ZonedDateTime.parse("2026-12-24T09:30:00Z[Europe/London]")
    private val goal = Goal("g", deadline = "")
    private val locale = Locale.getDefault()

    @Before
    fun english() = Locale.setDefault(Locale.UK)

    @After
    fun restore() = Locale.setDefault(locale)

    @Test
    fun deadlineCountsDown() {
        fun note(day: String) = goalDeadline(goal.copy(deadline = day), now)?.note
        val far = goalDeadline(goal.copy(deadline = "2027-05-31", deadlineWhy = "before summer"), now)
        assertEquals("31 May 2027", far?.value)
        assertEquals("5 months left · before summer", far?.note)
        assertEquals("8 days left", note("2027-01-01"))
        assertEquals("Tomorrow", note("2026-12-25"))
        assertEquals("Today", note("2026-12-24"))
        assertEquals("1 day over", note("2026-12-23"))
        assertTrue(goalDeadline(goal.copy(deadline = "2026-12-23"), now)!!.late)
        assertEquals("None", goalDeadline(goal.copy(deadline = "none"), now)?.value)
        assertEquals("Not set yet", goalDeadline(goal, now)?.value)
        assertNull("an older server", goalDeadline(goal.copy(deadline = null), now))
    }

    @Test
    fun nextCheckIsTheEarliest() {
        fun next(goal: Goal) = goalNextCheck(goal, now).value
        assertEquals("Tomorrow, 09:00", next(goal.copy(resumeAt = "2026-12-28T09:00:00Z", nextCheckAt = "2026-12-25T09:00:00Z")))
        assertEquals("28 December, 09:00", next(goal.copy(resumeAt = "2026-12-28T09:00:00Z")))
        assertEquals("In a few minutes", next(goal.copy(resumeAt = "2026-12-24T09:00:00Z")))
        assertEquals("When you ask", next(goal))
        assertEquals("When you answer", next(goal.copy(question = "Which?", resumeAt = "2026-12-28T09:00:00Z")))
        assertEquals("None while paused", next(goal.copy(status = "paused")))
    }

    @Test
    fun headlineSaysWhatItWaitsFor() {
        val plan = listOf(GoalStep("a", true), GoalStep("b", blocked = "step 3", waitingOn = "other"), GoalStep("c", blocked = "the January sales", waitingOn = "date"))
        assertEquals("Waiting until 28 December: the January sales", goalHeadline(goal.copy(plan = plan, resumeAt = "2026-12-28T09:00:00Z"), now))
        assertEquals("Needs your answer", goalHeadline(goal.copy(plan = plan, question = "Which?"), now))
        assertEquals("In progress", goalHeadline(goal, now))
    }
}
