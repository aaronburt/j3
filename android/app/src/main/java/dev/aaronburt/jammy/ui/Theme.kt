package dev.aaronburt.jammy.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.colorspace.ColorSpaces
import dev.aaronburt.jammy.settings.Flavour
import kotlin.math.cos
import kotlin.math.sin

private val Light = lightColorScheme(
    primary = Color(0xFFC4085B),
    onPrimary = Color.White,
    primaryContainer = Color(0xFFFFD9E3),
    onPrimaryContainer = Color(0xFF3F001B),
    secondaryContainer = Color(0xFFF9DCE3),
    onSecondaryContainer = Color(0xFF3A1020),
    background = Color(0xFFFDF1F3),
    onBackground = Color(0xFF24151A),
    surface = Color(0xFFFDF1F3),
    onSurface = Color(0xFF24151A),
    onSurfaceVariant = Color(0xFF6B545B),
    surfaceContainerLowest = Color(0xFFFFFFFF),
    surfaceContainerLow = Color(0xFFFFF8F9),
    surfaceContainer = Color(0xFFFBE9ED),
    surfaceContainerHigh = Color(0xFFF6E2E7),
    surfaceContainerHighest = Color(0xFFF0DBE1),
    outline = Color(0xFF89727A),
    outlineVariant = Color(0xFFE4CBD2),
)

private val Dark = darkColorScheme(
    primary = Color(0xFFFF7FAB),
    onPrimary = Color(0xFF3F001B),
    primaryContainer = Color(0xFF8E0040),
    onPrimaryContainer = Color(0xFFFFD9E3),
    secondaryContainer = Color(0xFF4A2733),
    onSecondaryContainer = Color(0xFFFFD9E3),
    background = Color(0xFF15080B),
    onBackground = Color(0xFFF3DEE3),
    surface = Color(0xFF15080B),
    onSurface = Color(0xFFF3DEE3),
    onSurfaceVariant = Color(0xFFCDB0B8),
    surfaceContainerLowest = Color(0xFF100507),
    surfaceContainerLow = Color(0xFF1F0E13),
    surfaceContainer = Color(0xFF251218),
    surfaceContainerHigh = Color(0xFF30191F),
    surfaceContainerHighest = Color(0xFF3B2229),
    outline = Color(0xFF9B7F87),
    outlineVariant = Color(0xFF4C353C),
)

/** Turns a colour's hue by [degrees] in Oklab, keeping how light and strong it is. */
private fun Color.turn(degrees: Float): Color {
    val lab = convert(ColorSpaces.Oklab)
    val angle = Math.toRadians(degrees.toDouble())
    val a = (lab.green * cos(angle) - lab.blue * sin(angle)).toFloat()
    val b = (lab.green * sin(angle) + lab.blue * cos(angle)).toFloat()
    return Color(lab.red, a, b, alpha, ColorSpaces.Oklab).convert(ColorSpaces.Srgb)
}

/** The strawberry scheme above, turned to another flavour. Error colours stay. */
private fun ColorScheme.flavoured(flavour: Flavour): ColorScheme {
    val by = flavour.hue - Flavour.STRAWBERRY.hue
    if (by == 0f) return this
    return copy(
        primary = primary.turn(by),
        onPrimary = onPrimary.turn(by),
        primaryContainer = primaryContainer.turn(by),
        onPrimaryContainer = onPrimaryContainer.turn(by),
        inversePrimary = inversePrimary.turn(by),
        secondary = secondary.turn(by),
        secondaryContainer = secondaryContainer.turn(by),
        onSecondaryContainer = onSecondaryContainer.turn(by),
        tertiary = tertiary.turn(by),
        background = background.turn(by),
        onBackground = onBackground.turn(by),
        surface = surface.turn(by),
        onSurface = onSurface.turn(by),
        surfaceVariant = surfaceVariant.turn(by),
        onSurfaceVariant = onSurfaceVariant.turn(by),
        surfaceTint = surfaceTint.turn(by),
        surfaceContainerLowest = surfaceContainerLowest.turn(by),
        surfaceContainerLow = surfaceContainerLow.turn(by),
        surfaceContainer = surfaceContainer.turn(by),
        surfaceContainerHigh = surfaceContainerHigh.turn(by),
        surfaceContainerHighest = surfaceContainerHighest.turn(by),
        outline = outline.turn(by),
        outlineVariant = outlineVariant.turn(by),
    )
}

@Composable
fun JammyTheme(
    dark: Boolean = isSystemInDarkTheme(),
    flavour: Flavour = Flavour.STRAWBERRY,
    content: @Composable () -> Unit,
) {
    val scheme = remember(dark, flavour) { (if (dark) Dark else Light).flavoured(flavour) }
    MaterialTheme(colorScheme = scheme, content = content)
}
