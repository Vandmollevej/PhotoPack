package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.DatePickerDefaults
import androidx.compose.material3.DateRangePicker
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.rememberDateRangePickerState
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
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.domain.Selection
import io.github.vandmollevej.photopack.domain.ViewMode
import io.github.vandmollevej.photopack.library.GeotagsController
import io.github.vandmollevej.photopack.library.GeotagsPhase
import io.github.vandmollevej.photopack.library.GeotagsState
import io.github.vandmollevej.photopack.library.OpenPlace
import io.github.vandmollevej.photopack.library.Period
import io.github.vandmollevej.photopack.library.pickerStart
import io.github.vandmollevej.photopack.net.CityMatch
import io.github.vandmollevej.photopack.net.PlaceAction
import io.github.vandmollevej.photopack.net.PlacePosition
import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.geotags_all_places
import io.github.vandmollevej.photopack.resources.geotags_all_time
import io.github.vandmollevej.photopack.resources.geotags_cancel
import io.github.vandmollevej.photopack.resources.geotags_changed_many
import io.github.vandmollevej.photopack.resources.geotags_changed_one
import io.github.vandmollevej.photopack.resources.geotags_choose_country
import io.github.vandmollevej.photopack.resources.geotags_count_many
import io.github.vandmollevej.photopack.resources.geotags_count_one
import io.github.vandmollevej.photopack.resources.geotags_file_place
import io.github.vandmollevej.photopack.resources.geotags_loading
import io.github.vandmollevej.photopack.resources.geotags_loading_photos
import io.github.vandmollevej.photopack.resources.geotags_marked
import io.github.vandmollevej.photopack.resources.geotags_no_place
import io.github.vandmollevej.photopack.resources.geotags_not_changed
import io.github.vandmollevej.photopack.resources.geotags_not_written
import io.github.vandmollevej.photopack.resources.geotags_no_city
import io.github.vandmollevej.photopack.resources.geotags_nothing
import io.github.vandmollevej.photopack.resources.geotags_ok
import io.github.vandmollevej.photopack.resources.geotags_place_name
import io.github.vandmollevej.photopack.resources.geotags_remove_place
import io.github.vandmollevej.photopack.resources.geotags_save
import io.github.vandmollevej.photopack.resources.geotags_search_city
import io.github.vandmollevej.photopack.resources.geotags_select_all
import io.github.vandmollevej.photopack.resources.geotags_set_place
import io.github.vandmollevej.photopack.resources.geotags_undo
import io.github.vandmollevej.photopack.resources.geotags_write_files
import io.github.vandmollevej.photopack.resources.geotags_write_hint
import io.github.vandmollevej.photopack.resources.geotags_written_many
import io.github.vandmollevej.photopack.resources.geotags_written_one
import io.github.vandmollevej.photopack.resources.library_retry
import io.github.vandmollevej.photopack.resources.menu_geotags
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import kotlinx.coroutines.delay
import org.jetbrains.compose.resources.StringResource
import org.jetbrains.compose.resources.stringResource

/** What the person chose to give the marked photos: a city (with where it is) or a country alone. */
private class PlaceChoice(val country: String, val place: String, val position: PlacePosition?, val writeFiles: Boolean)

/**
 * Geotags (requirements R61 and R66), opened from the burger menu: the countries that the photos are in, with how many
 * photos are in each, then the photos of one country (or of a place in it, or the ones that have no place) in a period of
 * days or in every period, which can be marked and given a place (a city, which has a position, or a country), have it taken
 * away, or be given back the place of their file. A city's position can be written into the photo files too. A change can be
 * undone. The places are made on the NAS from the position in each picture. All the looks are placeholders made of what the
 * app has (see docs/DESIGN.md). [services] holds the server, the library and the thumbnails.
 */
@Composable
fun GeotagsScreen(services: AppServices, onBack: () -> Unit) {
    val scope = rememberCoroutineScope()
    // A login that DSM has ended is found by the library, which logs in again and so makes a new session and a new screen.
    val controller = remember(services) { GeotagsController(services.api, scope, onSessionEnded = services.library::retry) }
    DisposableEffect(controller) {
        controller.start()
        onDispose { controller.stop() }
    }
    val state by controller.state.collectAsState()
    var selection by remember { mutableStateOf(Selection()) }
    var picking by remember { mutableStateOf(false) }
    var pickingPeriod by remember { mutableStateOf(false) }

    ScreenFrame(
        title = Res.string.menu_geotags,
        onBack = {
            when {
                picking -> picking = false
                pickingPeriod -> pickingPeriod = false
                controller.back() -> selection = Selection()
                else -> onBack()
            }
        },
    ) {
        when {
            picking -> PlaceChooser(
                state = state,
                onLoadCountries = controller::loadCountries,
                onSearch = controller::searchCities,
                onSave = { choice ->
                    controller.change(selection.ids.toList(), PlaceAction.Set, choice.country, choice.place, choice.position, choice.writeFiles)
                    selection = Selection()
                    picking = false
                },
                onCancel = { picking = false },
            )
            pickingPeriod -> PeriodPicker(
                current = state.period,
                startAt = pickerStart(state.period, state.open?.first.orEmpty()),
                onDone = { period ->
                    controller.choosePeriod(period)
                    selection = Selection() // what was marked may not be in the new list, and a change must only reach what is shown
                    pickingPeriod = false
                },
                onCancel = { pickingPeriod = false },
            )
            state.open == null -> PlacesList(state, onOpen = controller::open, onRetry = controller::retry)
            else -> PlaceOfPhotos(
                state = state,
                services = services,
                selection = selection,
                onSelectionChange = { selection = it },
                onPickPeriod = { pickingPeriod = true },
                onChoosePlace = { place ->
                    controller.choosePlace(place)
                    selection = Selection() // as with the period: only what is shown can be marked
                },
                onSetPlace = { picking = true },
                onClear = {
                    controller.change(selection.ids.toList(), PlaceAction.Clear)
                    selection = Selection()
                },
                onReset = {
                    controller.change(selection.ids.toList(), PlaceAction.Reset)
                    selection = Selection()
                },
                onUndo = controller::undo,
                onRetry = controller::retry,
            )
        }
    }
}

/** A plain line or two in the middle, with a way to try again when something went wrong. */
@Composable
private fun Message(text: StringResource, onRetry: (() -> Unit)? = null) {
    Box(Modifier.fillMaxSize().padding(EdgePadding), contentAlignment = Alignment.Center) {
        Column(
            Modifier.widthIn(max = 420.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Text(stringResource(text), color = PhotoPackColors.Brown, textAlign = TextAlign.Center)
            if (onRetry != null) {
                PillButton(Res.string.library_retry, onRetry, Modifier.widthIn(min = 192.dp))
            }
        }
    }
}

@Composable
private fun countText(count: Int): String =
    if (count == 1) stringResource(Res.string.geotags_count_one) else stringResource(Res.string.geotags_count_many, count.toString())

/** The dates of the oldest and the newest photo, as the server writes them (year, month and day). */
private fun period(first: String, last: String): String {
    val from = first.take(10)
    val to = last.take(10)
    return if (from == to) from else "$from – $to"
}

@Composable
private fun PlacesList(state: GeotagsState, onOpen: (OpenPlace) -> Unit, onRetry: () -> Unit) {
    val summary = state.summary
    when {
        summary == null && state.phase == GeotagsPhase.Failed ->
            Message((state.problem ?: Problem.Unexpected).sentence(), onRetry)
        summary == null -> Message(Res.string.geotags_loading)
        summary.countries.isEmpty() && summary.noPlace == null -> Message(Res.string.geotags_nothing)
        else -> Column(Modifier.fillMaxSize()) {
            // A reading that fails after the list has come is said above it, and the list stays.
            if (state.phase == GeotagsPhase.Failed) {
                Text(
                    stringResource((state.problem ?: Problem.Unexpected).sentence()),
                    color = PhotoPackColors.Brown,
                    modifier = Modifier.padding(horizontal = EdgePadding, vertical = 8.dp),
                )
            }
            LazyColumn(Modifier.weight(1f), contentPadding = PaddingValues(horizontal = EdgePadding)) {
                items(summary.countries, key = { it.code }) { country ->
                    PlaceRow(
                        title = country.name,
                        count = country.count,
                        first = country.first,
                        last = country.last,
                        onClick = { onOpen(OpenPlace(country.code, country.name, null, country.first, country.last)) },
                    )
                }
                summary.noPlace?.let { none ->
                    item(key = "no-place") {
                        PlaceRow(
                            title = stringResource(Res.string.geotags_no_place),
                            count = none.count,
                            first = none.first,
                            last = none.last,
                            onClick = { onOpen(OpenPlace(null, "", null, none.first, none.last)) },
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun PlaceRow(title: String, count: Int, first: String, last: String, onClick: () -> Unit) {
    Column(Modifier.fillMaxWidth().clickable(role = Role.Button, onClick = onClick)) {
        Column(Modifier.padding(vertical = 12.dp)) {
            Text(title, color = PhotoPackColors.Brown)
            Text(countText(count) + " · " + period(first, last), color = PhotoPackColors.Brown)
        }
        Box(Modifier.fillMaxWidth().height(1.dp).background(PhotoPackColors.Edge))
    }
}

/** A pill with a frame in the edge colour and brown text, as the button that changes the view of the photos is. */
@Composable
private fun TextPill(text: String, onClick: () -> Unit) {
    Box(
        Modifier
            .height(40.dp)
            .clip(CircleShape)
            .border(1.dp, PhotoPackColors.Edge, CircleShape)
            .clickable(role = Role.Button, onClick = onClick)
            .padding(horizontal = 16.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(text, color = PhotoPackColors.Brown)
    }
}

/** The one after [current] in [all], and null (every one) after the last; the first when [current] is null. */
private fun <T> next(all: List<T>, current: T?): T? {
    if (current == null) return all.firstOrNull()
    val at = all.indexOf(current)
    return if (at < 0) all.firstOrNull() else all.getOrNull(at + 1)
}

@Composable
private fun PlaceOfPhotos(
    state: GeotagsState,
    services: AppServices,
    selection: Selection,
    onSelectionChange: (Selection) -> Unit,
    onPickPeriod: () -> Unit,
    onChoosePlace: (String?) -> Unit,
    onSetPlace: () -> Unit,
    onClear: () -> Unit,
    onReset: () -> Unit,
    onUndo: () -> Unit,
    onRetry: () -> Unit,
) {
    val open = state.open ?: return
    val cities = state.summary?.countries?.firstOrNull { it.code == open.country }?.places?.map { it.name }.orEmpty()
    Column(Modifier.fillMaxSize()) {
        Column(Modifier.padding(horizontal = EdgePadding), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(
                if (open.country == null) stringResource(Res.string.geotags_no_place) else open.name,
                color = PhotoPackColors.Brown,
            )
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                TextPill(state.period?.text ?: stringResource(Res.string.geotags_all_time), onClick = onPickPeriod)
                if (cities.isNotEmpty()) {
                    TextPill(
                        open.place ?: stringResource(Res.string.geotags_all_places),
                        onClick = { onChoosePlace(next(cities, open.place)) },
                    )
                }
            }
        }
        Box(Modifier.weight(1f).fillMaxWidth()) {
            when {
                state.photos.isNotEmpty() -> PhotoOverview(
                    photos = state.photos,
                    mode = ViewMode.Squares,
                    selection = selection,
                    onSelectionChange = onSelectionChange,
                    thumbnails = services.thumbnails,
                    modifier = Modifier.fillMaxSize(),
                )
                state.photosPhase == GeotagsPhase.Failed ->
                    Message((state.photosProblem ?: Problem.Unexpected).sentence(), onRetry)
                state.photosPhase == GeotagsPhase.Loading || !state.photosComplete -> Message(Res.string.geotags_loading_photos)
                else -> Message(Res.string.geotags_nothing)
            }
        }
        Column(
            Modifier.fillMaxWidth().padding(EdgePadding),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            // What went wrong is said, also when photos are listed above it.
            state.photosProblem?.takeIf { state.photos.isNotEmpty() }?.let {
                Text(stringResource(it.sentence()), color = PhotoPackColors.Brown)
            }
            state.change?.let { note ->
                if (note.changed > 0) {
                    Text(
                        if (note.changed == 1) {
                            stringResource(Res.string.geotags_changed_one)
                        } else {
                            stringResource(Res.string.geotags_changed_many, note.changed.toString())
                        },
                        color = PhotoPackColors.Brown,
                    )
                }
                if (note.failed > 0) {
                    Text(stringResource(Res.string.geotags_not_changed, note.failed.toString()), color = PhotoPackColors.Brown)
                }
                if (note.written > 0) {
                    Text(
                        if (note.written == 1) {
                            stringResource(Res.string.geotags_written_one)
                        } else {
                            stringResource(Res.string.geotags_written_many, note.written.toString())
                        },
                        color = PhotoPackColors.Brown,
                    )
                }
                if (note.notWritten > 0) {
                    Text(stringResource(Res.string.geotags_not_written, note.notWritten.toString()), color = PhotoPackColors.Brown)
                }
                if (note.batchIds.isNotEmpty()) {
                    PillButton(Res.string.geotags_undo, onUndo, Modifier.fillMaxWidth(), enabled = !state.working)
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                PillButton(
                    Res.string.geotags_select_all,
                    { onSelectionChange(Selection(state.photos.map { it.id }.toSet())) },
                    Modifier.weight(1f),
                    enabled = state.photos.isNotEmpty() && !state.working,
                )
                if (selection.isSelecting) {
                    Text(stringResource(Res.string.geotags_marked, selection.ids.size.toString()), color = PhotoPackColors.Brown)
                }
            }
            if (selection.isSelecting) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    PillButton(Res.string.geotags_set_place, onSetPlace, Modifier.weight(1f), enabled = !state.working)
                    PillButton(Res.string.geotags_remove_place, onClear, Modifier.weight(1f), enabled = !state.working)
                    PillButton(Res.string.geotags_file_place, onReset, Modifier.weight(1f), enabled = !state.working)
                }
            }
        }
    }
}

/**
 * The platform's date range picker, in the four colours: the person taps the first and the last day. "All time" takes the period
 * away, and "OK" takes the days that are chosen (one tap is one day).
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun PeriodPicker(current: Period?, startAt: Long?, onDone: (Period?) -> Unit, onCancel: () -> Unit) {
    val picker = rememberDateRangePickerState(
        initialSelectedStartDateMillis = current?.firstDay,
        initialSelectedEndDateMillis = current?.lastDay,
        initialDisplayedMonthMillis = startAt,
    )
    val brown = PhotoPackColors.Brown
    Column(Modifier.fillMaxSize()) {
        DateRangePicker(
            state = picker,
            modifier = Modifier.weight(1f),
            showModeToggle = false,
            colors = DatePickerDefaults.colors(
                containerColor = PhotoPackColors.Cream,
                titleContentColor = brown,
                headlineContentColor = brown,
                weekdayContentColor = brown,
                subheadContentColor = brown,
                navigationContentColor = brown,
                yearContentColor = brown,
                currentYearContentColor = PhotoPackColors.RoyalBlue,
                selectedYearContentColor = PhotoPackColors.Cream,
                selectedYearContainerColor = PhotoPackColors.RoyalBlue,
                dayContentColor = brown,
                selectedDayContentColor = PhotoPackColors.Cream,
                selectedDayContainerColor = PhotoPackColors.RoyalBlue,
                todayContentColor = PhotoPackColors.RoyalBlue,
                todayDateBorderColor = PhotoPackColors.RoyalBlue,
                dayInSelectionRangeContentColor = brown,
                dayInSelectionRangeContainerColor = PhotoPackColors.Edge,
                dividerColor = PhotoPackColors.Edge,
            ),
        )
        Row(
            Modifier.fillMaxWidth().padding(EdgePadding),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            PillButton(Res.string.geotags_cancel, onCancel, Modifier.weight(1f))
            PillButton(Res.string.geotags_all_time, { onDone(null) }, Modifier.weight(1f))
            PillButton(
                Res.string.geotags_ok,
                {
                    val start = picker.selectedStartDateMillis
                    val end = picker.selectedEndDateMillis ?: start
                    if (start != null && end != null) onDone(Period(minOf(start, end), maxOf(start, end)))
                },
                Modifier.weight(1f),
                enabled = picker.selectedStartDateMillis != null,
            )
        }
    }
}

/**
 * Where to give the marked photos a place: a city found by its name (it has a position, which can be written into the photo
 * files too), or a country alone from the list, with a name for the place if wanted.
 */
@Composable
private fun PlaceChooser(
    state: GeotagsState,
    onLoadCountries: () -> Unit,
    onSearch: (String) -> Unit,
    onSave: (PlaceChoice) -> Unit,
    onCancel: () -> Unit,
) {
    LaunchedEffect(Unit) { onLoadCountries() }
    var query by remember { mutableStateOf("") }
    var city by remember { mutableStateOf<CityMatch?>(null) }
    var country by remember { mutableStateOf<String?>(null) }
    var place by remember { mutableStateOf("") }
    var writeFiles by remember { mutableStateOf(true) }
    // The search starts when the person has stopped typing for a moment.
    LaunchedEffect(query) {
        delay(300)
        onLoadCountries() // asks again if the countries could not be read
        onSearch(query)
    }
    val searching = query.trim().length >= 2
    Column(
        Modifier.fillMaxSize().padding(horizontal = EdgePadding),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        GeotagsField(query, Res.string.geotags_search_city) { query = it }
        when {
            // What could not be read is said, and typing again asks again.
            state.lookupProblem != null -> Box(Modifier.weight(1f)) {
                Text(stringResource(state.lookupProblem.sentence()), color = PhotoPackColors.Brown)
            }
            // The search has answered for the text that is typed, and no city has such a name.
            searching && state.cities.isEmpty() && state.citiesFor == query.trim() ->
                Box(Modifier.weight(1f)) { Text(stringResource(Res.string.geotags_no_city), color = PhotoPackColors.Brown) }
            searching && state.cities.isNotEmpty() -> LazyColumn(Modifier.weight(1f)) {
                items(state.cities) { found ->
                    Text(
                        found.name + " · " + found.countryName,
                        color = if (found == city) PhotoPackColors.RoyalBlue else PhotoPackColors.Brown,
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable(role = Role.Button) {
                                city = found
                                country = null
                            }
                            .padding(vertical = 10.dp),
                    )
                }
            }
            searching -> Box(Modifier.weight(1f)) { Text(stringResource(Res.string.geotags_loading), color = PhotoPackColors.Brown) }
            state.countries.isNotEmpty() -> Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(stringResource(Res.string.geotags_choose_country), color = PhotoPackColors.Brown)
                LazyColumn(Modifier.weight(1f)) {
                    items(state.countries, key = { it.code }) { entry ->
                        Text(
                            entry.name,
                            color = if (entry.code == country) PhotoPackColors.RoyalBlue else PhotoPackColors.Brown,
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable(role = Role.Button) {
                                    country = entry.code
                                    city = null
                                }
                                .padding(vertical = 10.dp),
                        )
                    }
                }
            }
            else -> Box(Modifier.weight(1f)) { Text(stringResource(Res.string.geotags_loading), color = PhotoPackColors.Brown) }
        }
        // What is chosen stays in view when the list above changes with the text.
        val chosen = city?.let { it.name + " · " + it.countryName } ?: state.countries.firstOrNull { it.code == country }?.name
        if (chosen != null) {
            Text(chosen, color = PhotoPackColors.RoyalBlue)
        }
        if (country != null) {
            GeotagsField(place, Res.string.geotags_place_name) { place = it }
        }
        if (city != null) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .toggleable(value = writeFiles, role = Role.Checkbox, onValueChange = { writeFiles = it }),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Checkbox(
                    checked = writeFiles,
                    onCheckedChange = null,
                    colors = CheckboxDefaults.colors(
                        checkedColor = PhotoPackColors.RoyalBlue,
                        uncheckedColor = PhotoPackColors.Edge,
                        checkmarkColor = PhotoPackColors.Cream,
                    ),
                )
                Text(stringResource(Res.string.geotags_write_files), color = PhotoPackColors.Brown)
            }
            Text(stringResource(Res.string.geotags_write_hint), color = PhotoPackColors.Brown)
        }
        Row(
            Modifier.fillMaxWidth().padding(bottom = EdgePadding),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            PillButton(Res.string.geotags_cancel, onCancel, Modifier.weight(1f))
            PillButton(
                Res.string.geotags_save,
                {
                    val chosenCity = city
                    val chosenCountry = country
                    when {
                        chosenCity != null -> onSave(PlaceChoice(chosenCity.country, chosenCity.name, chosenCity.position, writeFiles))
                        chosenCountry != null -> onSave(PlaceChoice(chosenCountry, place, null, false))
                    }
                },
                Modifier.weight(1f),
                enabled = city != null || country != null,
            )
        }
    }
}

/** The platform's text field in the four colours, as the login screen has them. */
@Composable
private fun GeotagsField(value: String, label: StringResource, onValueChange: (String) -> Unit) {
    val brown = PhotoPackColors.Brown
    OutlinedTextField(
        value = value,
        onValueChange = onValueChange,
        label = { Text(stringResource(label)) },
        singleLine = true,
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
