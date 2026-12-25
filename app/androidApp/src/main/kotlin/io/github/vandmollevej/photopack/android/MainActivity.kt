package io.github.vandmollevej.photopack.android

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import io.github.vandmollevej.photopack.App
import io.github.vandmollevej.photopack.net.AndroidSecureStore

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val secureStore = AndroidSecureStore(applicationContext)
        setContent { App(secureStore) }
    }
}
