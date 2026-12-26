package io.github.vandmollevej.photopack.ui

import kotlin.test.Test
import kotlin.test.assertEquals

class PeopleSymbolsTest {
    // A symbol is built from its path when it is first used, and a path that cannot be read would stop the app at that
    // moment (as for the symbols in SymbolsTest).
    private val all = listOf(PeopleSymbols.QuestionMark, PeopleSymbols.Close)

    @Test
    fun everySymbolIsBuiltFromItsPathAt24Dp() {
        all.forEach { symbol ->
            assertEquals(24f, symbol.defaultWidth.value, symbol.name)
            assertEquals(24f, symbol.defaultHeight.value, symbol.name)
        }
    }

    @Test
    fun theSymbolsHaveTheirOwnNamesAndDifferFromThoseOfTheMenu() {
        val names = all.map { it.name } + listOf(Symbols.Person.name, Symbols.Face.name)
        assertEquals(names.size, names.toSet().size)
    }
}
