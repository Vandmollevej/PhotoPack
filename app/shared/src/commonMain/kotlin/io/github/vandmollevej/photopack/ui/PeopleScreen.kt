package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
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
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.domain.Selection
import io.github.vandmollevej.photopack.domain.ViewMode
import io.github.vandmollevej.photopack.net.Person
import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.people.ApiPeopleSource
import io.github.vandmollevej.photopack.people.FaceImageLoader
import io.github.vandmollevej.photopack.people.PeopleController
import io.github.vandmollevej.photopack.people.PeoplePhase
import io.github.vandmollevej.photopack.people.PeopleSource
import io.github.vandmollevej.photopack.people.PeopleState
import io.github.vandmollevej.photopack.people.PersonPhotosController
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.library_retry
import io.github.vandmollevej.photopack.resources.menu_people
import io.github.vandmollevej.photopack.resources.people_loading
import io.github.vandmollevej.photopack.resources.people_none_yet
import io.github.vandmollevej.photopack.resources.people_not_set_up
import io.github.vandmollevej.photopack.resources.people_off
import io.github.vandmollevej.photopack.resources.people_off_ask
import io.github.vandmollevej.photopack.resources.people_photos_count
import io.github.vandmollevej.photopack.resources.people_progress
import io.github.vandmollevej.photopack.resources.people_turn_on
import io.github.vandmollevej.photopack.resources.people_unnamed
import io.github.vandmollevej.photopack.resources.people_who_is_this
import io.github.vandmollevej.photopack.resources.people_working
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import org.jetbrains.compose.resources.StringResource
import org.jetbrains.compose.resources.stringResource

/**
 * People (requirement R47), opened from the burger menu: the people of the photos as round pictures of their faces with
 * their names, the named ones first, and a button at the top that asks who the faces are that nobody has named
 * ([FaceTrainingScreen]). A tap on a person opens the photos that the person is in. What is shown rests only on the folders
 * that the user may read in DSM: the server sees to that. [services] holds the server, the library and the thumbnails.
 */
@Composable
fun PeopleScreen(services: AppServices, onBack: () -> Unit) {
    val scope = rememberCoroutineScope()
    val source = remember(services.api) { ApiPeopleSource(services.api) }
    val faces = remember(source) { FaceImageLoader<ImageBitmap>(source, decode = ::decodeImage, weigh = ImageBitmap::memoryBytes) }
    val controller = remember(source) { PeopleController(source, scope) }
    DisposableEffect(controller) {
        controller.start()
        onDispose { controller.stop() }
    }
    val state by controller.state.collectAsState()
    var open by remember { mutableStateOf<Person?>(null) }
    var training by remember { mutableStateOf(false) }

    val person = open
    when {
        training -> FaceTrainingScreen(services, onBack = {
            training = false
            controller.retry() // what was answered has changed the people
        })
        person != null -> PersonPage(services, source, person, onBack = { open = null })
        else -> ScreenFrame(title = Res.string.menu_people, onBack = onBack) {
            PeopleContent(
                state = state,
                faces = faces,
                onOpen = { open = it },
                onTrain = { training = true },
                onSwitchOn = controller::switchOn,
                onRetry = controller::retry,
            )
        }
    }
}

@Composable
private fun Message(text: StringResource, modifier: Modifier = Modifier) {
    Text(stringResource(text), color = PhotoPackColors.Brown, textAlign = TextAlign.Center, modifier = modifier)
}

@Composable
private fun PeopleContent(
    state: PeopleState,
    faces: FaceImageLoader<ImageBitmap>,
    onOpen: (Person) -> Unit,
    onTrain: () -> Unit,
    onSwitchOn: () -> Unit,
    onRetry: () -> Unit,
) {
    val centred = Modifier.fillMaxSize().padding(EdgePadding)
    when {
        state.phase == PeoplePhase.Loading -> Column(centred, Arrangement.Center, Alignment.CenterHorizontally) { Message(Res.string.people_loading) }
        state.phase == PeoplePhase.NotSetUp -> Column(centred, Arrangement.Center, Alignment.CenterHorizontally) { Message(Res.string.people_not_set_up) }
        state.phase == PeoplePhase.Off -> Column(centred, Arrangement.spacedBy(16.dp, Alignment.CenterVertically), Alignment.CenterHorizontally) {
            Message(Res.string.people_off)
            if (state.status?.canSetUp == true) {
                PillButton(Res.string.people_turn_on, onSwitchOn, Modifier.widthIn(max = 420.dp).fillMaxWidth(), enabled = !state.switchingOn)
            } else {
                Message(Res.string.people_off_ask)
            }
        }
        state.phase == PeoplePhase.Failed && state.people.isEmpty() ->
            Column(centred, Arrangement.spacedBy(16.dp, Alignment.CenterVertically), Alignment.CenterHorizontally) {
                Text(stringResource((state.problem ?: Problem.Unexpected).sentence()), color = PhotoPackColors.Brown, textAlign = TextAlign.Center)
                PillButton(Res.string.library_retry, onRetry, Modifier.widthIn(max = 420.dp).fillMaxWidth())
            }
        else -> PeopleGrid(state, faces, onOpen, onTrain, onRetry)
    }
}

@Composable
private fun PeopleGrid(
    state: PeopleState,
    faces: FaceImageLoader<ImageBitmap>,
    onOpen: (Person) -> Unit,
    onTrain: () -> Unit,
    onRetry: () -> Unit,
) {
    val status = state.status
    LazyVerticalGrid(
        columns = GridCells.Fixed(3),
        modifier = Modifier.fillMaxSize(),
        contentPadding = androidx.compose.foundation.layout.PaddingValues(EdgePadding),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        item(span = { GridItemSpan(maxLineSpan) }) {
            Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (state.phase == PeoplePhase.Failed) {
                    Text(stringResource((state.problem ?: Problem.Unexpected).sentence()), color = PhotoPackColors.Brown)
                    PillButton(Res.string.library_retry, onRetry, Modifier.fillMaxWidth())
                }
                if ((status?.faces ?: 0) > 0) {
                    PillButton(Res.string.people_who_is_this, onTrain, Modifier.fillMaxWidth())
                }
                if (status != null && status.state == "working") {
                    Text(stringResource(Res.string.people_working), color = PhotoPackColors.Brown)
                    Text(stringResource(Res.string.people_progress, status.photosDone, status.photosTotal), color = PhotoPackColors.Brown)
                }
                if (state.people.isEmpty() && state.phase == PeoplePhase.Ready) {
                    Text(stringResource(Res.string.people_none_yet), color = PhotoPackColors.Brown)
                }
            }
        }
        items(state.people, key = { it.id }) { person ->
            Column(
                Modifier.clickable(role = Role.Button) { onOpen(person) },
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                FaceCircle(person.coverFaceId, faces, Modifier.fillMaxWidth())
                Text(
                    person.name ?: stringResource(Res.string.people_unnamed),
                    color = PhotoPackColors.Brown,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    textAlign = TextAlign.Center,
                )
            }
        }
    }
}

/** The photos that one person is in, as the photo overview shows photos (squares, by day). */
@Composable
private fun PersonPage(services: AppServices, source: PeopleSource, person: Person, onBack: () -> Unit) {
    val scope = rememberCoroutineScope()
    val photos = remember(person.id) { PersonPhotosController(source, person.id, scope) }
    DisposableEffect(photos) {
        photos.start()
        onDispose { photos.stop() }
    }
    val state by photos.state.collectAsState()
    ScreenFrame(title = Res.string.menu_people, onBack = onBack) {
        Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(
                person.name ?: stringResource(Res.string.people_unnamed),
                color = PhotoPackColors.Brown,
                modifier = Modifier.padding(horizontal = EdgePadding),
            )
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
    }
}
