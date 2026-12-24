package dev.aaronburt.jammy.ui

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.unit.dp

/** The line icons of the redesign; the core Material set has no chat, goal or activity icon. */
object JammyIcons {
    val Home = stroke("Home", "M4 11l8-7 8 7v8a1 1 0 0 1-1 1h-4v-6H9v6H5a1 1 0 0 1-1-1z")
    val Chat = stroke("Chat", "M5 5h14a1.5 1.5 0 0 1 1.5 1.5v9A1.5 1.5 0 0 1 19 17h-8l-5 4v-4H5a1.5 1.5 0 0 1-1.5-1.5v-9A1.5 1.5 0 0 1 5 5z")
    val Goal = stroke("Goal", circle(8.5f), circle(4f), circle(0.6f))
    val Activity = stroke("Activity", "M3 12h4l3-7 4 14 3-7h4")
    val Terminal = stroke("Terminal", "M5 8l4 4-4 4M12 17h7")
    val Send = stroke("Send", "M12 19V6M6 11l6-6 6 6")
    val Done = stroke("Done", "M5 12.5l4.5 4.5L19 7.5")
    val Failed = stroke("Failed", "M6 6l12 12M18 6L6 18")
    val Clock = stroke("Clock", circle(8.5f), "M12 7.5V12l3 2")
    val Person = stroke("Person", "M12 11.5a3.5 3.5 0 1 0 0-7a3.5 3.5 0 0 0 0 7z", "M5 20c.8-3.8 3.5-5.5 7-5.5s6.2 1.7 7 5.5")
    val Open = stroke("Open", "M9 6l6 6-6 6")

    private fun circle(r: Float) = "M${12 - r} 12a$r $r 0 1 0 ${2 * r} 0a$r $r 0 1 0 ${-2 * r} 0z"

    private fun stroke(name: String, vararg paths: String): ImageVector =
        ImageVector.Builder(name, 24.dp, 24.dp, 24f, 24f).apply {
            for (path in paths) {
                addPath(
                    PathParser().parsePathString(path).toNodes(),
                    stroke = SolidColor(Color.Black),
                    strokeLineWidth = 1.8f,
                    strokeLineCap = StrokeCap.Round,
                    strokeLineJoin = StrokeJoin.Round,
                )
            }
        }.build()
}
