package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.back
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import org.jetbrains.compose.resources.StringResource
import org.jetbrains.compose.resources.stringResource

/**
 * The frame of every screen that the burger menu opens: the whole screen in cream, inside the safe area (clear of the status
 * bar and the home indicator), with a back button and the title side by side at the top, and [content] below them. Nothing
 * else: no bar colour, line or shadow, until the owner decides (see docs/DESIGN.md). The screen covers the app, so a touch
 * on it never reaches what is behind it.
 */
@Composable
internal fun ScreenFrame(title: StringResource, onBack: () -> Unit, content: @Composable () -> Unit = {}) {
    Column(
        Modifier
            .fillMaxSize()
            .background(PhotoPackColors.Cream)
            .pointerInput(Unit) { detectTapGestures { } }
            .safeDrawingPadding(),
    ) {
        Row(
            Modifier.fillMaxWidth().padding(EdgePadding),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            CircleButton(Symbols.ArrowBack, stringResource(Res.string.back), onBack)
            Text(stringResource(title), color = PhotoPackColors.Brown)
        }
        Box(Modifier.weight(1f).fillMaxWidth()) { content() }
    }
}
