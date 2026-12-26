package io.github.vandmollevej.photopack.net

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.longOrNull

// What PhotoPack says about where the photos are (requirements R61 and R66). The server makes the places on the NAS from the
// position in each picture, so the app only shows them.

/** One place in a country (a city) and how many photos are in it. */
data class PlaceCount(val name: String, val count: Int)

/**
 * A country with photos in it. [first] and [last] are when the oldest and the newest photo of it were taken, as the server
 * writes a time ("2025-01-01T12:00:00Z"). A photo that is in no city is in [count] and in no place of [places].
 */
data class CountryPlaces(
    val code: String,
    val name: String,
    val count: Int,
    val first: String,
    val last: String,
    val places: List<PlaceCount>,
)

/** The photos that have no place: no position in the file, or a position at sea. */
data class NoPlace(val count: Int, val first: String, val last: String)

data class PlacesSummary(val countries: List<CountryPlaces>, val noPlace: NoPlace?)

/** A country that a place can be given in. */
data class CountryName(val code: String, val name: String)

/** What can be done to the place of photos. */
enum class PlaceAction(val wire: String) {
    /** Give the photos a country, and a place in it if wanted. */
    Set("set"),

    /** Say that the photos have no place, whatever their files say. */
    Clear("clear"),

    /** Give the photos back the place that their files say. */
    Reset("reset"),
}

/** A photo whose place was not changed, and why (the server's word: "not found" or "not allowed"). */
data class FailedPhoto(val photoId: String, val reason: String)

/**
 * The answer to a change of places. [batchId] names the change, so that it can be undone; it is null when nothing changed.
 * [written] is how many photo files got the position (when it was asked for), and [notWritten] lists the photos whose files did
 * not, with the server's word for why ("not supported", "no write access", "too big", "file changed", "switched off"): their
 * place is changed all the same.
 */
data class PlaceChange(
    val batchId: String?,
    val changed: Int,
    val failed: List<FailedPhoto>,
    val written: Int = 0,
    val notWritten: List<FailedPhoto> = emptyList(),
)

/** What an undo did: [restored] photos got their place back, and [filesRestored] files were given back what they had. */
data class UndoResult(val restored: Int, val skipped: Int, val filesRestored: Int = 0, val filesSkipped: Int = 0)

/** A place on the earth, in degrees: north and east are positive. */
data class PlacePosition(val latitude: Double, val longitude: Double)

/** A city that was found by its name, with where it is. */
data class CityMatch(
    val name: String,
    val country: String,
    val countryName: String,
    val position: PlacePosition,
    val population: Long,
)

/**
 * Which photos a list is asked for: the ones in a country (and a place in it), or the ones with no place, in a period. The
 * period is two times as the server reads them ("2025-01-01T00:00:00Z"): [from] is in it and [to] is not.
 */
data class PhotoFilter(
    val country: String? = null,
    val place: String? = null,
    val noPlace: Boolean = false,
    val from: String? = null,
    val to: String? = null,
) {
    internal fun query(): List<Pair<String, String>> = listOfNotNull(
        country?.let { "country" to it },
        place?.let { "place" to it },
        if (noPlace) "no_place" to "true" else null,
        from?.let { "from" to it },
        to?.let { "to" to it },
    )
}

internal fun parsePlaces(element: JsonElement): PlacesSummary? {
    val o = element as? JsonObject ?: return null
    val list = o["countries"] as? JsonArray ?: return null
    val countries = list.mapNotNull { c ->
        val co = c as? JsonObject ?: return@mapNotNull null
        val code = co["code"].asText() ?: return@mapNotNull null
        CountryPlaces(
            code = code,
            name = co["name"].asText() ?: code,
            count = co["count"].asInt() ?: 0,
            first = co["first"].asText().orEmpty(),
            last = co["last"].asText().orEmpty(),
            places = (co["places"] as? JsonArray).orEmpty().mapNotNull { p ->
                val po = p as? JsonObject ?: return@mapNotNull null
                val name = po["name"].asText() ?: return@mapNotNull null
                PlaceCount(name, po["count"].asInt() ?: 0)
            },
        )
    }
    val none = (o["no_place"] as? JsonObject)?.let {
        NoPlace(it["count"].asInt() ?: 0, it["first"].asText().orEmpty(), it["last"].asText().orEmpty())
    }
    return PlacesSummary(countries, none)
}

internal fun parseCountryName(element: JsonElement): CountryName? {
    val o = element as? JsonObject ?: return null
    val code = o["code"].asText() ?: return null
    return CountryName(code, o["name"].asText() ?: code)
}

internal fun parseFailed(element: JsonElement?): List<FailedPhoto> = (element as? JsonArray).orEmpty().mapNotNull { f ->
    val fo = f as? JsonObject ?: return@mapNotNull null
    FailedPhoto(fo["photo_id"].asText() ?: return@mapNotNull null, fo["error"].asText().orEmpty())
}

internal fun parsePlaceChange(element: JsonElement): PlaceChange? {
    val o = element as? JsonObject ?: return null
    val changed = o["changed"].asInt() ?: return null
    return PlaceChange(
        batchId = o["batch_id"].asText()?.takeIf { it.isNotEmpty() },
        changed = changed,
        failed = parseFailed(o["failed"]),
        written = o["written"].asInt() ?: 0,
        notWritten = parseFailed(o["not_written"]),
    )
}

internal fun parseCity(element: JsonElement): CityMatch? {
    val o = element as? JsonObject ?: return null
    val name = o["name"].asText() ?: return null
    val country = o["country"].asText() ?: return null
    val lat = (o["latitude"] as? JsonPrimitive)?.doubleOrNull ?: return null
    val lon = (o["longitude"] as? JsonPrimitive)?.doubleOrNull ?: return null
    return CityMatch(
        name = name,
        country = country,
        countryName = o["country_name"].asText() ?: country,
        position = PlacePosition(lat, lon),
        population = (o["population"] as? JsonPrimitive)?.longOrNull ?: 0L,
    )
}

internal fun parseUndoResult(element: JsonElement): UndoResult? {
    val o = element as? JsonObject ?: return null
    return UndoResult(
        o["restored"].asInt() ?: return null,
        o["skipped"].asInt() ?: 0,
        o["files_restored"].asInt() ?: 0,
        o["files_skipped"].asInt() ?: 0,
    )
}
