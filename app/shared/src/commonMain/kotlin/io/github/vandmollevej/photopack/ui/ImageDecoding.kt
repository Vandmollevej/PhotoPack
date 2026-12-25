package io.github.vandmollevej.photopack.ui

import androidx.compose.ui.graphics.ImageBitmap

/**
 * Turns the bytes of a JPEG, PNG or other picture file into an image that can be drawn, or null when they are not a
 * picture. The platform does it (BitmapFactory on Android, Skia on iPhone). It runs off the main thread.
 */
expect fun decodeImage(bytes: ByteArray): ImageBitmap?

/** What a decoded picture takes in memory (four bytes a pixel), for the budget of the thumbnail cache. */
fun ImageBitmap.memoryBytes(): Int = (width.toLong() * height.toLong() * 4L).coerceAtMost(Int.MAX_VALUE.toLong()).toInt()
