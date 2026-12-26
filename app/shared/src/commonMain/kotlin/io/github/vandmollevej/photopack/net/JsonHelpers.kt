package io.github.vandmollevej.photopack.net

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.intOrNull

// Answers from DSM and from Synology's QuickConnect server are read defensively: whatever is missing, or is of another
// type than expected, is simply left out.

internal fun JsonElement?.asText(): String? = (this as? JsonPrimitive)?.takeIf { it.isString }?.content

/** A host name, or null for what Synology writes when there is none: nothing, or the word NULL. */
internal fun JsonElement?.asHost(): String? =
    asText()?.trim()?.takeIf { it.isNotEmpty() && !it.equals("null", ignoreCase = true) }

internal fun JsonElement?.asInt(): Int? = (this as? JsonPrimitive)?.intOrNull

internal fun JsonElement?.asHosts(): List<String> = (this as? JsonArray)?.mapNotNull { it.asHost() } ?: emptyList()

internal fun JsonElement?.asBool(): Boolean? = (this as? JsonPrimitive)?.booleanOrNull
