package io.github.vandmollevej.photopack

import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import io.github.vandmollevej.photopack.net.LoginController
import io.github.vandmollevej.photopack.net.LoginPhase
import io.github.vandmollevej.photopack.net.SecureStore
import io.github.vandmollevej.photopack.net.createHttpClient
import io.github.vandmollevej.photopack.theme.PhotoPackTheme
import io.github.vandmollevej.photopack.ui.AppShell
import io.github.vandmollevej.photopack.ui.LoginScreen

/**
 * The root of the app, shared by Android and iPhone. It shows the login until DSM has accepted it, then the app.
 * [secureStore] is where the platform keeps the remembered login (the Keychain on iPhone, the Keystore on Android).
 */
@Composable
fun App(secureStore: SecureStore) {
    PhotoPackTheme {
        val scope = rememberCoroutineScope()
        val http = remember { createHttpClient() }
        DisposableEffect(http) { onDispose { http.close() } }
        val controller = remember(secureStore) { LoginController(secureStore, scope, http) }
        LaunchedEffect(controller) { controller.start() }
        val state by controller.state.collectAsState()

        if (state.phase == LoginPhase.LoggedIn) {
            AppShell(onLogout = controller::logout)
        } else {
            LoginScreen(state, onChange = controller::update, onSubmit = controller::submit)
        }
    }
}
