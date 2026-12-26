package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.net.FaceModels
import io.github.vandmollevej.photopack.people.FaceImageLoader
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.library_retry
import io.github.vandmollevej.photopack.resources.people_models_failed
import io.github.vandmollevej.photopack.resources.people_models_failed_ask
import io.github.vandmollevej.photopack.resources.people_models_progress
import io.github.vandmollevej.photopack.resources.people_models_retrying
import io.github.vandmollevej.photopack.resources.people_models_working
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import org.jetbrains.compose.resources.StringResource
import org.jetbrains.compose.resources.stringResource

// UNSPECIFIED: nothing has been given for the look of People and Face training except the question mark in front of a face
// that nobody has named (requirement R47). Everything here is made from what the app already has (docs/DESIGN.md): the
// four colours, the pill of the footer buttons, the round buttons, the frame in the edge colour that waits for a picture,
// and the sizes that are already in use (44 dp, 16 dp, 12 dp, 4 dp).

/**
 * The picture of a face as a circle. It is an empty frame in the edge colour until the picture has come from the server, and
 * stays one when the server has none. The size is the width that the caller gives it.
 */
@Composable
internal fun FaceCircle(faceId: String?, loader: FaceImageLoader<ImageBitmap>, modifier: Modifier = Modifier) {
    var image by remember(faceId) { mutableStateOf<ImageBitmap?>(null) }
    LaunchedEffect(faceId) {
        image = if (faceId == null) null else loader.load(faceId)
    }
    Box(
        modifier
            .aspectRatio(1f)
            .clip(CircleShape)
            .background(PhotoPackColors.Edge),
    ) {
        image?.let {
            Image(bitmap = it, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
        }
    }
}

/** The question mark in front of a face: a blue circle with a cream question mark, as big as a round button. */
@Composable
internal fun QuestionBadge(modifier: Modifier = Modifier) {
    Box(
        modifier
            .size(CircleSize)
            .clip(CircleShape)
            .background(PhotoPackColors.RoyalBlue),
        contentAlignment = Alignment.Center,
    ) {
        Icon(PeopleSymbols.QuestionMark, contentDescription = null, tint = PhotoPackColors.Cream, modifier = Modifier.size(24.dp))
    }
}

/** The pill of the footer buttons (blue, cream text) with a text that is not a fixed one, such as a name. */
@Composable
internal fun TextPill(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true) {
    Box(
        modifier
            .height(CircleSize)
            .clip(CircleShape)
            .background(PhotoPackColors.RoyalBlue)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Text(text, color = PhotoPackColors.Cream, maxLines = 1)
    }
}

/** The pill of a footer button that is not selected (cream, a frame in the edge colour, brown text). */
@Composable
internal fun QuietPill(label: StringResource, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true) {
    Box(
        modifier
            .height(CircleSize)
            .clip(CircleShape)
            .background(PhotoPackColors.Cream)
            .border(1.dp, PhotoPackColors.Edge, CircleShape)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Text(stringResource(label), color = PhotoPackColors.Brown)
    }
}

/**
 * What the screens of People and Face training say while face recognition waits for its models. The server downloads them once,
 * the first time an administrator switches face recognition on (the package is too small to carry them): everybody sees how
 * much has come, and when it did not work, an administrator, who is the one who can do something about it, sees why and gets a
 * button to try again. Brown text on the plain background and the pill that is already used: nothing new.
 */
@Composable
internal fun ModelsNotice(
    models: FaceModels,
    canSetUp: Boolean,
    busy: Boolean,
    onRetry: () -> Unit,
    modifier: Modifier = Modifier,
    centred: Boolean = false,
) {
    val align = if (centred) TextAlign.Center else TextAlign.Start
    Column(modifier, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        if (models.state == "failed") {
            Text(stringResource(Res.string.people_models_failed), color = PhotoPackColors.Brown, textAlign = align, modifier = Modifier.fillMaxWidth())
            if (canSetUp) {
                models.error?.let { Text(it, color = PhotoPackColors.Brown, textAlign = align, modifier = Modifier.fillMaxWidth()) }
                PillButton(Res.string.library_retry, onRetry, Modifier.fillMaxWidth(), enabled = !busy)
            } else {
                Text(stringResource(Res.string.people_models_failed_ask), color = PhotoPackColors.Brown, textAlign = align, modifier = Modifier.fillMaxWidth())
            }
        } else {
            Text(stringResource(Res.string.people_models_working), color = PhotoPackColors.Brown, textAlign = align, modifier = Modifier.fillMaxWidth())
            if (models.totalBytes > 0) {
                Text(
                    stringResource(Res.string.people_models_progress, models.doneBytes / BYTES_PER_MB, models.totalBytes / BYTES_PER_MB),
                    color = PhotoPackColors.Brown,
                    textAlign = align,
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            if (models.error != null) {
                Text(stringResource(Res.string.people_models_retrying), color = PhotoPackColors.Brown, textAlign = align, modifier = Modifier.fillMaxWidth())
            }
        }
    }
}

private const val BYTES_PER_MB = 1_000_000

/** A field for a name, in the colours of the fields of the login: a blue frame while it is in use, the edge colour otherwise. */
@Composable
internal fun NameField(
    value: String,
    onValueChange: (String) -> Unit,
    label: StringResource,
    enabled: Boolean,
    onDone: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val brown = PhotoPackColors.Brown
    OutlinedTextField(
        value = value,
        onValueChange = onValueChange,
        label = { Text(stringResource(label)) },
        singleLine = true,
        enabled = enabled,
        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Words, imeAction = ImeAction.Done),
        keyboardActions = KeyboardActions(onDone = { onDone() }),
        colors = OutlinedTextFieldDefaults.colors(
            focusedTextColor = brown,
            unfocusedTextColor = brown,
            disabledTextColor = brown,
            focusedContainerColor = PhotoPackColors.Cream,
            unfocusedContainerColor = PhotoPackColors.Cream,
            disabledContainerColor = PhotoPackColors.Cream,
            cursorColor = PhotoPackColors.RoyalBlue,
            focusedBorderColor = PhotoPackColors.RoyalBlue,
            unfocusedBorderColor = PhotoPackColors.Edge,
            disabledBorderColor = PhotoPackColors.Edge,
            focusedLabelColor = PhotoPackColors.RoyalBlue,
            unfocusedLabelColor = brown,
            disabledLabelColor = brown,
        ),
        modifier = modifier.fillMaxWidth(),
    )
}
