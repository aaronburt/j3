package dev.aaronburt.jammy.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.colorspace.ColorSpaces
import androidx.compose.ui.text.ExperimentalTextApi
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontVariation
import androidx.compose.ui.text.font.FontWeight
import dev.aaronburt.jammy.R
import dev.aaronburt.jammy.settings.Flavour
import kotlin.math.cos
import kotlin.math.sin

private val Light = lightColorScheme(
    primary = Color(0xFFC4085B),
    onPrimary = Color.White,
    primaryContainer = Color(0xFFFBE3EA),
    onPrimaryContainer = Color(0xFF3F001B),
    secondaryContainer = Color(0xFFFBE3EA),
    onSecondaryContainer = Color(0xFF3A1020),
    background = Color(0xFFFCF1F3),
    onBackground = Color(0xFF24101A),
    surface = Color(0xFFFCF1F3),
    onSurface = Color(0xFF24101A),
    onSurfaceVariant = Color(0xFF6F555D),
    surfaceContainerLowest = Color(0xFFFFFFFF),
    surfaceContainerLow = Color(0xFFFFFFFF),
    surfaceContainer = Color(0xFFFFFFFF),
    surfaceContainerHigh = Color(0xFFFFF8F9),
    surfaceContainerHighest = Color(0xFFF7ECEF),
    outline = Color(0xFF89727A),
    outlineVariant = Color(0xFFEDDCE1),
)

private val Dark = darkColorScheme(
    primary = Color(0xFFFF7FAB),
    onPrimary = Color(0xFF3F001B),
    primaryContainer = Color(0xFF4A2733),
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

/** Jammy's own colours, turned the same way. Green still means it worked. */
private fun JammyColors.flavoured(flavour: Flavour): JammyColors {
    val by = flavour.hue - Flavour.STRAWBERRY.hue
    if (by == 0f) return this
    return copy(
        header = header.turn(by),
        onHeader = onHeader.turn(by),
        card = card.turn(by),
        paper = paper.turn(by),
        mine = mine.turn(by),
        code = code.turn(by),
        onCode = onCode.turn(by),
    )
}

/** The colours Jammy uses that Material has no role for. */
@Immutable
data class JammyColors(
    /** The plum panel at the top of Home. */
    val header: Color,
    val onHeader: Color,
    /** Cards on the pink background. */
    val card: Color,
    /** The plain ground behind a chat. */
    val paper: Color,
    /** The person's own messages. */
    val mine: Color,
    val code: Color,
    val onCode: Color,
    val ok: Color,
)

private val LightJammy = JammyColors(
    header = Color(0xFF2B1118),
    onHeader = Color(0xFFFCEBF0),
    card = Color.White,
    paper = Color.White,
    mine = Color(0xFFF7ECEF),
    code = Color(0xFF1F0E13),
    onCode = Color(0xFFF6E4E9),
    ok = Color(0xFF1F7A4D),
)

private val DarkJammy = JammyColors(
    header = Color(0xFF2B1118),
    onHeader = Color(0xFFFCEBF0),
    card = Color(0xFF251218),
    paper = Color(0xFF15080B),
    mine = Color(0xFF30191F),
    code = Color(0xFF0C0305),
    onCode = Color(0xFFF6E4E9),
    ok = Color(0xFF6FD3A1),
)

private val LocalJammyColors = staticCompositionLocalOf { LightJammy }

val jammy: JammyColors
    @Composable get() = LocalJammyColors.current

@OptIn(ExperimentalTextApi::class)
private fun family(resource: Int, vararg weights: Int) = FontFamily(
    weights.map { Font(resource, FontWeight(it), variationSettings = FontVariation.Settings(FontVariation.weight(it))) },
)

private val Onest = family(R.font.onest, 400, 500, 600, 700)

/** The web UI's heading face. */
private val Unbounded = family(R.font.unbounded, 600, 700)

private val JammyType = Typography().let { type ->
    fun TextStyle.body() = copy(fontFamily = Onest)
    fun TextStyle.display() = copy(fontFamily = Unbounded, fontWeight = FontWeight.Bold, letterSpacing = TextStyle.Default.letterSpacing)
    Typography(
        displayLarge = type.displayLarge.display(),
        displayMedium = type.displayMedium.display(),
        displaySmall = type.displaySmall.display(),
        headlineLarge = type.headlineLarge.display(),
        headlineMedium = type.headlineMedium.display(),
        headlineSmall = type.headlineSmall.display(),
        titleLarge = type.titleLarge.body().copy(fontWeight = FontWeight.SemiBold),
        titleMedium = type.titleMedium.body().copy(fontWeight = FontWeight.SemiBold),
        titleSmall = type.titleSmall.body().copy(fontWeight = FontWeight.SemiBold),
        bodyLarge = type.bodyLarge.body(),
        bodyMedium = type.bodyMedium.body(),
        bodySmall = type.bodySmall.body(),
        labelLarge = type.labelLarge.body(),
        labelMedium = type.labelMedium.body(),
        labelSmall = type.labelSmall.body(),
    )
}

@Composable
fun JammyTheme(
    dark: Boolean = isSystemInDarkTheme(),
    flavour: Flavour = Flavour.STRAWBERRY,
    content: @Composable () -> Unit,
) {
    val scheme = remember(dark, flavour) { (if (dark) Dark else Light).flavoured(flavour) }
    val own = remember(dark, flavour) { (if (dark) DarkJammy else LightJammy).flavoured(flavour) }
    CompositionLocalProvider(LocalJammyColors provides own) {
        MaterialTheme(colorScheme = scheme, typography = JammyType, content = content)
    }
}
