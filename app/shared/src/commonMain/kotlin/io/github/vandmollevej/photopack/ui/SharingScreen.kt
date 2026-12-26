package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.domain.Selection
import io.github.vandmollevej.photopack.domain.ViewMode
import io.github.vandmollevej.photopack.net.FolderGrant
import io.github.vandmollevej.photopack.net.NewShare
import io.github.vandmollevej.photopack.net.Share
import io.github.vandmollevej.photopack.net.SharingResult
import io.github.vandmollevej.photopack.net.createShare
import io.github.vandmollevej.photopack.net.setFolderGrant
import io.github.vandmollevej.photopack.net.setPublicUrl
import io.github.vandmollevej.photopack.net.sharingSettings
import io.github.vandmollevej.photopack.net.splitNames
import io.github.vandmollevej.photopack.resources.*
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import kotlinx.coroutines.launch
import org.jetbrains.compose.resources.StringResource
import org.jetbrains.compose.resources.stringResource

// UNSPECIFIED: no look has been given for these screens. Only what the app already has: the four colours, the pill, the
// selected and not selected look of a round button, the platform's text fields and checkbox (see docs/DESIGN.md).

/** The lifetimes a share can be given, in hours. */
internal val Lifetimes: List<Pair<Int, StringResource>> = listOf(
    1 to Res.string.share_1_hour,
    24 to Res.string.share_1_day,
    168 to Res.string.share_7_days,
    720 to Res.string.share_30_days,
    8760 to Res.string.share_1_year,
)

/** A choice among a few: blue when chosen, else the ring of the edge colour. */
@Composable
internal fun Choice(label: String, chosen: Boolean, onClick: () -> Unit) {
    val look = if (chosen) {
        Modifier.background(PhotoPackColors.RoyalBlue)
    } else {
        Modifier.background(PhotoPackColors.Cream).border(1.dp, PhotoPackColors.Edge, CircleShape)
    }
    Box(
        Modifier.height(CircleSize).clip(CircleShape).then(look)
            .selectable(selected = chosen, role = Role.RadioButton, onClick = onClick)
            .padding(horizontal = EdgePadding),
        contentAlignment = Alignment.Center,
    ) {
        Text(label, color = if (chosen) PhotoPackColors.Cream else PhotoPackColors.Brown)
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun Choices(content: @Composable () -> Unit) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        content()
    }
}

@Composable
internal fun ShareField(value: String, onValueChange: (String) -> Unit, label: StringResource, hidden: Boolean = false) {
    val brown = PhotoPackColors.Brown
    OutlinedTextField(
        value = value,
        onValueChange = onValueChange,
        label = { Text(stringResource(label)) },
        singleLine = true,
        visualTransformation = if (hidden) PasswordVisualTransformation() else VisualTransformation.None,
        colors = OutlinedTextFieldDefaults.colors(
            focusedTextColor = brown,
            unfocusedTextColor = brown,
            focusedContainerColor = PhotoPackColors.Cream,
            unfocusedContainerColor = PhotoPackColors.Cream,
            cursorColor = PhotoPackColors.RoyalBlue,
            focusedBorderColor = PhotoPackColors.RoyalBlue,
            unfocusedBorderColor = PhotoPackColors.Edge,
            focusedLabelColor = PhotoPackColors.RoyalBlue,
            unfocusedLabelColor = brown,
        ),
        modifier = Modifier.fillMaxWidth(),
    )
}

@Composable
internal fun Line(text: String) = Text(text, color = PhotoPackColors.Brown)

/** What went wrong: the server's own sentence when it gave one. */
@Composable
internal fun Failure(failure: SharingResult.Failed) =
    Line(failure.message ?: stringResource(failure.problem.sentence()))

@Composable
internal fun Scrolling(content: @Composable () -> Unit) {
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(EdgePadding),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        content()
    }
}

private enum class Page { Form, Pick, Who }

/**
 * Sharing (requirement R64), opened from the burger menu: share a folder or selected photos as a link, with people or with
 * a group. An administrator also names here who may share, and the public address of links.
 */
@Composable
fun SharingScreen(services: AppServices, onBack: () -> Unit) {
    val library by services.library.state.collectAsState()
    var page by remember { mutableStateOf(Page.Form) }
    var selection by remember { mutableStateOf(Selection()) }
    var folderId by remember { mutableStateOf<String?>(null) }
    var kind by remember { mutableStateOf("link") }
    var hours by remember { mutableStateOf(168) }
    var password by remember { mutableStateOf("") }
    var oneTime by remember { mutableStateOf(false) }
    var recipients by remember { mutableStateOf("") }
    var users by remember { mutableStateOf("") }
    var group by remember { mutableStateOf<String?>(null) }
    var made by remember { mutableStateOf<Share?>(null) }
    var failure by remember { mutableStateOf<SharingResult.Failed?>(null) }
    var working by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    val folders = library.folders.filter { it.rights.share }
    val photos = folderId == null

    ScreenFrame(title = Res.string.menu_sharing, onBack = { if (page == Page.Form) onBack() else page = Page.Form }) {
        val done = made
        when {
            page == Page.Who -> WhoMayShare(services)
            page == Page.Pick -> Column(Modifier.fillMaxSize()) {
                Box(Modifier.weight(1f)) {
                    PhotoOverview(
                        photos = library.photos,
                        mode = ViewMode.Squares,
                        selection = selection,
                        onSelectionChange = { selection = it },
                        thumbnails = services.thumbnails,
                    )
                }
                Column(Modifier.padding(EdgePadding), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Line(
                        if (selection.isSelecting) stringResource(Res.string.share_selected, selection.ids.size)
                        else stringResource(Res.string.share_pick_hint),
                    )
                    PillButton(Res.string.share_save, { page = Page.Form }, Modifier.fillMaxWidth())
                }
            }
            done != null -> Scrolling {
                Line(done.title)
                val url = done.url
                if (url == null) {
                    Line(stringResource(Res.string.share_done))
                } else {
                    val clipboard = LocalClipboardManager.current
                    var copied by remember { mutableStateOf(false) }
                    Line(stringResource(Res.string.share_link_ready))
                    SelectionContainer { Line(url) }
                    PillButton(
                        if (copied) Res.string.share_copied else Res.string.share_copy,
                        {
                            clipboard.setText(AnnotatedString(url))
                            copied = true
                        },
                        Modifier.fillMaxWidth(),
                    )
                }
                PillButton(Res.string.share_new, { made = null }, Modifier.fillMaxWidth())
            }
            else -> Scrolling {
                Line(stringResource(Res.string.share_what))
                Choices {
                    folders.forEach { f -> Choice(f.name, folderId == f.id) { folderId = f.id } }
                    Choice(stringResource(Res.string.share_photos), photos) {
                        folderId = null
                        page = Page.Pick
                    }
                }
                if (folders.isEmpty()) Line(stringResource(Res.string.share_no_folders))
                if (photos && selection.isSelecting) Line(stringResource(Res.string.share_selected, selection.ids.size))

                Line(stringResource(Res.string.share_with))
                Choices {
                    Choice(stringResource(Res.string.share_kind_link), kind == "link") { kind = "link" }
                    Choice(stringResource(Res.string.share_kind_users), kind == "users") { kind = "users" }
                    Choice(stringResource(Res.string.share_kind_group), kind == "group") { kind = "group" }
                }
                if (kind == "users") ShareField(users, { users = it }, Res.string.share_users)
                if (kind == "group") {
                    Choices { library.me?.groups.orEmpty().forEach { g -> Choice(g, group == g) { group = g } } }
                }

                Line(stringResource(Res.string.share_expires_after))
                Choices { Lifetimes.forEach { (h, label) -> Choice(stringResource(label), hours == h) { hours = h } } }

                if (kind == "link") {
                    ShareField(password, { password = it }, Res.string.share_password, hidden = true)
                    Row(
                        Modifier.fillMaxWidth().toggleable(oneTime, role = Role.Checkbox) { oneTime = it },
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Checkbox(
                            checked = oneTime,
                            onCheckedChange = null,
                            colors = CheckboxDefaults.colors(
                                checkedColor = PhotoPackColors.RoyalBlue,
                                uncheckedColor = PhotoPackColors.Edge,
                                checkmarkColor = PhotoPackColors.Cream,
                            ),
                        )
                        Line(stringResource(Res.string.share_one_time))
                    }
                    ShareField(recipients, { recipients = it }, Res.string.share_recipients)
                }

                failure?.let { Failure(it) }
                val something = !photos || selection.isSelecting
                val someone = when (kind) {
                    "users" -> splitNames(users).isNotEmpty()
                    "group" -> group != null
                    else -> true
                }
                if (something && someone && !working) {
                    PillButton(
                        Res.string.share_create,
                        {
                            working = true
                            failure = null
                            scope.launch {
                                val new = NewShare(
                                    kind = kind,
                                    folderId = folderId,
                                    photoIds = if (photos) selection.ids.toList() else emptyList(),
                                    expiresInHours = hours,
                                    password = password,
                                    oneTime = oneTime,
                                    recipients = splitNames(recipients),
                                    userIds = splitNames(users),
                                    group = group,
                                )
                                when (val result = services.api.createShare(new)) {
                                    is SharingResult.Ok -> {
                                        made = result.value
                                        password = ""
                                        selection = Selection()
                                    }
                                    is SharingResult.Failed -> failure = result
                                }
                                working = false
                            }
                        },
                        Modifier.fillMaxWidth(),
                    )
                }
                if (library.me?.isAdmin == true) {
                    PillButton(Res.string.share_who, { page = Page.Who }, Modifier.fillMaxWidth())
                }
            }
        }
    }
}

/** For administrators: who may share in each folder, and the address that new links begin with. */
@Composable
private fun WhoMayShare(services: AppServices) {
    var folders by remember { mutableStateOf<List<FolderGrant>>(emptyList()) }
    var address by remember { mutableStateOf("") }
    var failure by remember { mutableStateOf<SharingResult.Failed?>(null) }
    var saved by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    LaunchedEffect(Unit) {
        when (val result = services.api.sharingSettings()) {
            is SharingResult.Ok -> {
                folders = result.value.folders
                address = result.value.publicUrl
            }
            is SharingResult.Failed -> failure = result
        }
    }
    fun save(request: suspend () -> SharingResult<Unit>) {
        saved = false
        failure = null
        scope.launch {
            when (val result = request()) {
                is SharingResult.Ok -> saved = true
                is SharingResult.Failed -> failure = result
            }
        }
    }

    Scrolling {
        failure?.let { Failure(it) }
        if (saved) Line(stringResource(Res.string.share_saved))
        ShareField(address, { address = it }, Res.string.share_address)
        PillButton(Res.string.share_save, { save { services.api.setPublicUrl(address.trim()) } }, Modifier.fillMaxWidth())
        Line(stringResource(Res.string.share_who_hint))
        folders.forEach { folder ->
            var users by remember(folder) { mutableStateOf(folder.users.joinToString(", ")) }
            var groups by remember(folder) { mutableStateOf(folder.groups.joinToString(", ")) }
            Line(folder.name)
            ShareField(users, { users = it }, Res.string.share_users)
            ShareField(groups, { groups = it }, Res.string.share_groups)
            PillButton(
                Res.string.share_save,
                { save { services.api.setFolderGrant(folder.folderId, splitNames(users), splitNames(groups)) } },
                Modifier.fillMaxWidth(),
            )
        }
    }
}
