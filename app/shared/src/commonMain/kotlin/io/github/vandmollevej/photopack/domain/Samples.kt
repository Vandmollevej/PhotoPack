package io.github.vandmollevej.photopack.domain

/** Demo photos so the screens have something to show before the app talks to a server. */
fun samplePhotos(count: Int = 48): List<Photo> {
    val base = 1_766_620_800_000L // 2025-12-25T00:00:00Z
    val day = 86_400_000L
    val hour = 3_600_000L
    val shapes = listOf(4000 to 3000, 3000 to 4000, 3000 to 3000, 4000 to 2250)
    return List(count) { i ->
        val (width, height) = shapes[i % shapes.size]
        Photo(
            id = "demo-$i",
            takenAtEpochMillis = base - (i / 4) * day - (i % 4) * hour,
            kind = when (i % 9) {
                0 -> MediaKind.Live
                4 -> MediaKind.Video
                else -> MediaKind.Photo
            },
            width = width,
            height = height,
        )
    }
}

/** Width divided by height of the picture as it was taken; 1 when the size is not known. */
fun Photo.aspect(): Float = if (width > 0 && height > 0) width.toFloat() / height.toFloat() else 1f

/** The same picture turned upright: always at most 1 (taller than wide), used by the adapted view. */
fun Photo.uprightAspect(): Float = aspect().let { if (it > 1f) 1f / it else it }
