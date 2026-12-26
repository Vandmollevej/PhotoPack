package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.domain.Selection
import io.github.vandmollevej.photopack.domain.ViewMode
import io.github.vandmollevej.photopack.net.Person
import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.people.FaceImageLoader
import io.github.vandmollevej.photopack.people.PeopleSource
import io.github.vandmollevej.photopack.people.PersonFacesController
import io.github.vandmollevej.photopack.people.PersonFacesState
import io.github.vandmollevej.photopack.people.PersonPhotosController
import io.github.vandmollevej.photopack.people.PersonPhotosState
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.library_retry
import io.github.vandmollevej.photopack.resources.menu_people
import io.github.vandmollevej.photopack.resources.people_cancel
import io.github.vandmollevej.photopack.resources.people_faces_hint
import io.github.vandmollevej.photopack.resources.people_loading
import io.github.vandmollevej.photopack.resources.people_photos_count
import io.github.vandmollevej.photopack.resources.people_rename
import io.github.vandmollevej.photopack.resources.people_show_faces
import io.github.vandmollevej.photopack.resources.people_show_photos
import io.github.vandmollevej.photopack.resources.people_unnamed
import io.github.vandmollevej.photopack.resources.training_name_hint
import io.github.vandmollevej.photopack.resources.training_not_a_face
import io.github.vandmollevej.photopack.resources.training_not_this
import io.github.vandmollevej.photopack.resources.training_save
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import org.jetbrains.compose.resources.stringResource

/**
 * One person (requirement R47): the photos that the person is in, as the photo overview shows photos, and the faces of the
 * person, where a wrong one is taken out (tap it, then "Not [name]"), and the name can be changed. A name that another
 * person already has joins the two, which is how two people that are the same are made one. [onBack] also closes the page
 * after a new name, because the person may be another one then; the list of people is read again after it closes.
 */
@Composable
internal fun PersonPage(
    services: AppServices,
    source: PeopleSource,
    faces: FaceImageLoader<ImageBitmap>,
    person: Person,
    onBack: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    val photos = remember(person.id) { PersonPhotosController(source, person.id, scope) }
    val faceList = remember(person.id) { PersonFacesController(source, person.id, scope) }
    DisposableEffect(person.id) {
        photos.start()
        faceList.start()
        onDispose {
            photos.stop()
            faceList.stop()
        }
    }
    val photoState by photos.state.collectAsState()
    val faceState by faceList.state.collectAsState()
    var showFaces by remember(person.id) { mutableStateOf(false) }
    var renaming by remember(person.id) { mutableStateOf(false) }
    var typed by remember(person.id) { mutableStateOf(person.name.orEmpty()) }
    var selected by remember(person.id) { mutableStateOf<String?>(null) }
    val name = person.name ?: stringResource(Res.string.people_unnamed)

    LaunchedEffect(faceState.renamed) {
        if (faceState.renamed != null) onBack()
    }

    ScreenFrame(title = Res.string.menu_people, onBack = onBack) {
        Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(
                Modifier.padding(horizontal = EdgePadding),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text(name, color = PhotoPackColors.Brown, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                QuietPill(Res.string.people_rename, { renaming = !renaming }, Modifier.width(RenameWidth))
            }
            if (renaming) {
                Column(Modifier.padding(horizontal = EdgePadding), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    NameField(
                        value = typed,
                        onValueChange = { typed = it },
                        label = Res.string.training_name_hint,
                        enabled = !faceState.busy,
                        onDone = { faceList.rename(typed) },
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        PillButton(
                            Res.string.training_save,
                            { faceList.rename(typed) },
                            Modifier.weight(1f),
                            enabled = typed.isNotBlank() && !faceState.busy,
                        )
                        QuietPill(Res.string.people_cancel, { renaming = false }, Modifier.weight(1f))
                    }
                }
            }
            faceState.message?.let { Text(it, color = PhotoPackColors.Brown, modifier = Modifier.padding(horizontal = EdgePadding)) }
            // The two views: the photos of the person, and the faces of the person.
            Row(Modifier.padding(horizontal = EdgePadding), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                if (showFaces) {
                    QuietPill(Res.string.people_show_photos, { showFaces = false }, Modifier.weight(1f))
                    PillButton(Res.string.people_show_faces, {}, Modifier.weight(1f))
                } else {
                    PillButton(Res.string.people_show_photos, {}, Modifier.weight(1f))
                    QuietPill(Res.string.people_show_faces, { showFaces = true }, Modifier.weight(1f))
                }
            }
            if (showFaces) {
                FacesView(name, faceState, faces, selected, { selected = it }, faceList)
            } else {
                PhotosView(services, person, photoState, photos)
            }
        }
    }
}

// UNSPECIFIED: the width of a footer button (docs/DESIGN.md), for the button that changes the name.
private val RenameWidth = 96.dp

@Composable
private fun ColumnScope.PhotosView(services: AppServices, person: Person, state: PersonPhotosState, photos: PersonPhotosController) {
    if (state.problem != null) {
        Column(Modifier.padding(horizontal = EdgePadding), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(stringResource((state.problem ?: Problem.Unexpected).sentence()), color = PhotoPackColors.Brown)
            PillButton(Res.string.library_retry, photos::retry, Modifier.fillMaxWidth())
        }
    } else if (state.loading && state.photos.isEmpty()) {
        Text(stringResource(Res.string.people_loading), color = PhotoPackColors.Brown, modifier = Modifier.padding(horizontal = EdgePadding))
    } else {
        Text(
            stringResource(Res.string.people_photos_count, person.photos),
            color = PhotoPackColors.Brown,
            modifier = Modifier.padding(horizontal = EdgePadding),
        )
    }
    PhotoOverview(
        photos = state.photos,
        mode = ViewMode.Squares,
        selection = Selection(),
        onSelectionChange = {},
        thumbnails = services.thumbnails,
        modifier = Modifier.weight(1f),
    )
}

@Composable
private fun ColumnScope.FacesView(
    name: String,
    state: PersonFacesState,
    loader: FaceImageLoader<ImageBitmap>,
    selected: String?,
    onSelect: (String?) -> Unit,
    controller: PersonFacesController,
) {
    if (state.problem != null) {
        Column(Modifier.padding(horizontal = EdgePadding), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(stringResource((state.problem ?: Problem.Unexpected).sentence()), color = PhotoPackColors.Brown)
            PillButton(Res.string.library_retry, controller::retry, Modifier.fillMaxWidth())
        }
    } else if (selected != null) {
        // A face is chosen: say that it is not this person, or not a face, or leave it.
        Column(Modifier.padding(horizontal = EdgePadding), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            TextPill(
                stringResource(Res.string.training_not_this, name),
                onClick = {
                    controller.takeOut(selected)
                    onSelect(null)
                },
                modifier = Modifier.fillMaxWidth(),
                enabled = !state.busy,
            )
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                QuietPill(
                    Res.string.training_not_a_face,
                    {
                        controller.notAFace(selected)
                        onSelect(null)
                    },
                    Modifier.weight(1f),
                    enabled = !state.busy,
                )
                QuietPill(Res.string.people_cancel, { onSelect(null) }, Modifier.weight(1f))
            }
        }
    } else if (state.loading && state.faces.isEmpty()) {
        Text(stringResource(Res.string.people_loading), color = PhotoPackColors.Brown, modifier = Modifier.padding(horizontal = EdgePadding))
    } else {
        Text(stringResource(Res.string.people_faces_hint), color = PhotoPackColors.Brown, modifier = Modifier.padding(horizontal = EdgePadding))
    }
    LazyVerticalGrid(
        columns = GridCells.Fixed(4),
        modifier = Modifier.weight(1f),
        contentPadding = PaddingValues(EdgePadding),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        items(state.faces, key = { it.id }) { face ->
            // The chosen face has the 3 dp blue frame that a marked photo has in the overview.
            val frame = if (face.id == selected) Modifier.border(3.dp, PhotoPackColors.RoyalBlue, CircleShape) else Modifier
            FaceCircle(
                face.id,
                loader,
                Modifier.fillMaxWidth().then(frame).clickable(role = Role.Button) { onSelect(face.id) },
            )
        }
    }
}
