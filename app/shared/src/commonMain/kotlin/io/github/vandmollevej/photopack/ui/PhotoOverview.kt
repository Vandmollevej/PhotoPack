package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.staggeredgrid.LazyVerticalStaggeredGrid
import androidx.compose.foundation.lazy.staggeredgrid.StaggeredGridCells
import androidx.compose.foundation.lazy.staggeredgrid.StaggeredGridItemSpan
import androidx.compose.foundation.lazy.staggeredgrid.items
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.Dp
import io.github.vandmollevej.photopack.domain.MediaKind
import io.github.vandmollevej.photopack.domain.Photo
import io.github.vandmollevej.photopack.domain.Selection
import io.github.vandmollevej.photopack.domain.ViewMode
import io.github.vandmollevej.photopack.domain.Zoom
import io.github.vandmollevej.photopack.domain.aspect
import io.github.vandmollevej.photopack.domain.groupTimeline
import io.github.vandmollevej.photopack.domain.uprightAspect
import io.github.vandmollevej.photopack.theme.PhotoPackColors

/**
 * The overview of all photos, newest first, in one section per day (requirements R7, R39, R40, R43 and R71).
 * Holding a finger on a photo marks it; a tap marks or unmarks once something is marked.
 * There are no pictures yet, so each photo is drawn as an empty frame in its real shape.
 */
@Composable
fun PhotoOverview(
    photos: List<Photo>,
    mode: ViewMode,
    selection: Selection,
    onSelectionChange: (Selection) -> Unit,
    bottomPadding: Dp = 0.dp,
    modifier: Modifier = Modifier,
) {
    val sections = groupTimeline(photos, Zoom.Day)
    val columns = if (mode == ViewMode.Detail) 1 else 3
    LazyVerticalStaggeredGrid(
        columns = StaggeredGridCells.Fixed(columns),
        contentPadding = PaddingValues(start = 8.dp, end = 8.dp, bottom = bottomPadding),
        modifier = modifier.fillMaxSize(),
        verticalItemSpacing = 4.dp,
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        sections.forEach { section ->
            item(key = "header-${section.key}", span = StaggeredGridItemSpan.FullLine) {
                Text(
                    section.key,
                    color = PhotoPackColors.Brown,
                    modifier = Modifier.fillMaxWidth().padding(top = 12.dp, bottom = 4.dp),
                )
            }
            items(section.photos, key = { it.id }) { photo ->
                PhotoCell(
                    photo = photo,
                    mode = mode,
                    selected = photo.id in selection.ids,
                    onTap = { if (selection.isSelecting) onSelectionChange(selection.toggle(photo.id)) },
                    onLongPress = { onSelectionChange(selection.toggle(photo.id)) },
                )
            }
        }
    }
}

@Composable
private fun PhotoCell(
    photo: Photo,
    mode: ViewMode,
    selected: Boolean,
    onTap: () -> Unit,
    onLongPress: () -> Unit,
) {
    val ratio = when (mode) {
        ViewMode.Squares -> 1f
        ViewMode.ActualSize, ViewMode.Detail -> photo.aspect()
        ViewMode.Adapted -> photo.uprightAspect()
    }
    val frame = Modifier
        .fillMaxWidth()
        .aspectRatio(ratio)
        .background(PhotoPackColors.Edge)
        .let { if (selected) it.border(3.dp, PhotoPackColors.RoyalBlue) else it }
        .pointerInput(photo.id) {
            detectTapGestures(onTap = { onTap() }, onLongPress = { onLongPress() })
        }
    Column {
        Box(frame)
        if (mode == ViewMode.Detail) {
            val kind = when (photo.kind) {
                MediaKind.Photo -> "Photo"
                MediaKind.Live -> "Live"
                MediaKind.Video -> "Video"
            }
            Text("$kind, ${photo.width} x ${photo.height}", color = PhotoPackColors.Brown, modifier = Modifier.padding(vertical = 4.dp))
        }
    }
}
