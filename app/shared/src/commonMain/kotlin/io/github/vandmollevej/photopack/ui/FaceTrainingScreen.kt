package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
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
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.net.TrainingItem
import io.github.vandmollevej.photopack.people.ApiPeopleSource
import io.github.vandmollevej.photopack.people.FaceImageLoader
import io.github.vandmollevej.photopack.people.TrainingController
import io.github.vandmollevej.photopack.people.TrainingPhase
import io.github.vandmollevej.photopack.people.TrainingState
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.library_retry
import io.github.vandmollevej.photopack.resources.menu_face_training
import io.github.vandmollevej.photopack.resources.people_loading
import io.github.vandmollevej.photopack.resources.people_not_set_up
import io.github.vandmollevej.photopack.resources.people_off
import io.github.vandmollevej.photopack.resources.people_photos_count
import io.github.vandmollevej.photopack.resources.people_who_is_this
import io.github.vandmollevej.photopack.resources.training_done
import io.github.vandmollevej.photopack.resources.training_name_hint
import io.github.vandmollevej.photopack.resources.training_not_a_face
import io.github.vandmollevej.photopack.resources.training_not_this
import io.github.vandmollevej.photopack.resources.training_save
import io.github.vandmollevej.photopack.resources.training_take_out
import io.github.vandmollevej.photopack.resources.training_take_out_hint
import io.github.vandmollevej.photopack.resources.training_skip
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import org.jetbrains.compose.resources.stringResource

/**
 * Face training (requirements R24 and R47), opened from the burger menu or from People: the faces that nobody has named are
 * shown one group at a time, with a question mark in front of the clearest face, and the user says who it is: with one tap
 * on a name that the group looks like, or by typing a name. The answers are kept on the NAS and the program learns from
 * them, so it asks less and less. [services] holds the server, the library and the thumbnails.
 */
@Composable
fun FaceTrainingScreen(services: AppServices, onBack: () -> Unit) {
    val scope = rememberCoroutineScope()
    val source = remember(services.api) { ApiPeopleSource(services.api) }
    val faces = remember(source) { FaceImageLoader<ImageBitmap>(source, decode = ::decodeImage, weigh = ImageBitmap::memoryBytes) }
    val controller = remember(source) { TrainingController(source, scope) }
    DisposableEffect(controller) {
        controller.start()
        onDispose { controller.stop() }
    }
    val state by controller.state.collectAsState()

    ScreenFrame(title = Res.string.menu_face_training, onBack = onBack) {
        val item = state.item
        when {
            state.phase == TrainingPhase.Asking && item != null -> Question(state, item, faces, controller)
            else -> Column(
                Modifier.fillMaxSize().padding(EdgePadding),
                Arrangement.spacedBy(16.dp, Alignment.CenterVertically),
                Alignment.CenterHorizontally,
            ) {
                when (state.phase) {
                    TrainingPhase.Loading, TrainingPhase.Asking -> Text(stringResource(Res.string.people_loading), color = PhotoPackColors.Brown)
                    TrainingPhase.Finished -> Text(stringResource(Res.string.training_done), color = PhotoPackColors.Brown, textAlign = TextAlign.Center)
                    TrainingPhase.Off -> Text(stringResource(Res.string.people_off), color = PhotoPackColors.Brown, textAlign = TextAlign.Center)
                    TrainingPhase.Preparing -> state.status?.let {
                        ModelsNotice(
                            it.models,
                            canSetUp = it.canSetUp,
                            busy = state.retrying,
                            onRetry = controller::retryModels,
                            modifier = Modifier.widthIn(max = 420.dp).fillMaxWidth(),
                            centred = true,
                        )
                    }
                    TrainingPhase.NotSetUp -> Text(stringResource(Res.string.people_not_set_up), color = PhotoPackColors.Brown, textAlign = TextAlign.Center)
                    TrainingPhase.Failed -> {
                        Text(
                            stringResource((state.problem ?: Problem.Unexpected).sentence()),
                            color = PhotoPackColors.Brown,
                            textAlign = TextAlign.Center,
                        )
                        PillButton(Res.string.library_retry, controller::retry, Modifier.widthIn(max = 420.dp).fillMaxWidth())
                    }
                }
            }
        }
    }
}

/** One group of faces and the ways to answer. */
@Composable
private fun Question(state: TrainingState, item: TrainingItem, faces: FaceImageLoader<ImageBitmap>, controller: TrainingController) {
    var typed by remember(item.personId) { mutableStateOf("") }
    val canAnswer = !state.busy
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(EdgePadding),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // The clearest face, with the question mark in front of it.
        Box(Modifier.widthIn(max = 420.dp).fillMaxWidth(0.7f)) {
            FaceCircle(item.faceIds.firstOrNull(), faces, Modifier.fillMaxWidth())
            QuestionBadge(Modifier.align(Alignment.BottomEnd))
        }
        // The other faces of the group, so the user sees that they are one person.
        if (item.faceIds.size > 1) {
            val takeOutLabel = stringResource(Res.string.training_take_out)
            Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                item.faceIds.drop(1).forEach { id ->
                    FaceCircle(
                        id,
                        faces,
                        Modifier
                            .size(CircleSize)
                            .semantics { contentDescription = takeOutLabel }
                            .clickable(enabled = canAnswer, role = Role.Button) { controller.takeOut(id) },
                    )
                }
            }
            Text(stringResource(Res.string.training_take_out_hint), color = PhotoPackColors.Brown, textAlign = TextAlign.Center)
        }
        Text(stringResource(Res.string.people_who_is_this), color = PhotoPackColors.Brown)
        Text(stringResource(Res.string.people_photos_count, item.photos), color = PhotoPackColors.Brown)

        // The people that this group looks like: a tap on the name says yes, the cross says no.
        item.suggestions.forEach { suggestion ->
            Row(
                Modifier.widthIn(max = 420.dp).fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                TextPill(suggestion.name, onClick = { controller.accept(suggestion) }, modifier = Modifier.weight(1f), enabled = canAnswer)
                CircleButton(
                    icon = PeopleSymbols.Close,
                    label = stringResource(Res.string.training_not_this, suggestion.name),
                    onClick = { controller.refuse(suggestion) },
                )
            }
        }

        NameField(
            value = typed,
            onValueChange = { typed = it },
            label = Res.string.training_name_hint,
            enabled = canAnswer,
            onDone = { controller.name(typed) },
            modifier = Modifier.widthIn(max = 420.dp),
        )
        PillButton(
            Res.string.training_save,
            onClick = { controller.name(typed) },
            modifier = Modifier.widthIn(max = 420.dp).fillMaxWidth(),
            enabled = canAnswer && typed.isNotBlank(),
        )
        Row(
            Modifier.widthIn(max = 420.dp).fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            QuietPill(Res.string.training_skip, controller::skip, Modifier.weight(1f), enabled = canAnswer)
            QuietPill(Res.string.training_not_a_face, controller::notAFace, Modifier.weight(1f), enabled = canAnswer)
        }
        state.message?.let { Text(it, color = PhotoPackColors.Brown, textAlign = TextAlign.Center) }
        state.problem?.let { Text(stringResource(it.sentence()), color = PhotoPackColors.Brown, textAlign = TextAlign.Center) }
    }
}
