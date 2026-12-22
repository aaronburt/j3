package dev.aaronburt.jammy.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color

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

@Composable
fun JammyTheme(dark: Boolean = isSystemInDarkTheme(), content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = if (dark) Dark else Light, content = content)
}
