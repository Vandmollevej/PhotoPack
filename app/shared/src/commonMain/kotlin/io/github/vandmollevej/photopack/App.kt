package io.github.vandmollevej.photopack

import androidx.compose.runtime.Composable
import io.github.vandmollevej.photopack.theme.PhotoPackTheme
import io.github.vandmollevej.photopack.ui.AppShell

/** The root of the app, shared by Android and iPhone. */
@Composable
fun App() {
    PhotoPackTheme { AppShell() }
}
