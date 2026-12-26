package io.github.vandmollevej.photopack

import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.graphics.ImageBitmap
import io.github.vandmollevej.photopack.library.LibraryController
import io.github.vandmollevej.photopack.library.ThumbnailLoader
import io.github.vandmollevej.photopack.net.LoginController
import io.github.vandmollevej.photopack.net.LoginPhase
import io.github.vandmollevej.photopack.net.PhotoPackApi
import io.github.vandmollevej.photopack.net.SecureStore
import io.github.vandmollevej.photopack.net.createHttpClient
import io.github.vandmollevej.photopack.theme.PhotoPackTheme
import io.github.vandmollevej.photopack.ui.AppServices
import io.github.vandmollevej.photopack.ui.AppShell
import io.github.vandmollevej.photopack.ui.LoginScreen
import io.github.vandmollevej.photopack.ui.decodeImage
import io.github.vandmollevej.photopack.ui.memoryBytes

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

        val session = state.session
        if (state.phase == LoginPhase.LoggedIn && session != null) {
            // A new login (the first, or after DSM has ended the old one) is a new session, and so a new library.
            val api = remember(session) { PhotoPackApi(http, session) }
            val library = remember(api) { LibraryController(api, scope, onSessionEnded = controller::start) }
            val thumbnails = remember(api) {
                ThumbnailLoader<ImageBitmap>(api, decode = ::decodeImage, weigh = ImageBitmap::memoryBytes)
            }
            DisposableEffect(library) {
                library.start()
                onDispose { library.stop() }
            }
            val services = remember(api, library, thumbnails) { AppServices(api, library, thumbnails) }
            AppShell(services = services, onLogout = controller::logout)
        } else {
            LoginScreen(state, onChange = controller::update, onSubmit = controller::submit)
        }
    }
}
