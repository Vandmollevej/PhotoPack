package io.github.vandmollevej.photopack

import androidx.compose.ui.window.ComposeUIViewController
import io.github.vandmollevej.photopack.net.SecureStore

/** The entry point the Swift host calls: `MainViewControllerKt.MainViewController(secureStore:)`. */
fun MainViewController(secureStore: SecureStore) = ComposeUIViewController { App(secureStore) }
