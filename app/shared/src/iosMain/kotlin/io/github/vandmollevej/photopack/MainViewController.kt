package io.github.vandmollevej.photopack

import androidx.compose.ui.window.ComposeUIViewController

/** The entry point the Swift host calls: `MainViewControllerKt.MainViewController()`. */
fun MainViewController() = ComposeUIViewController { App() }
