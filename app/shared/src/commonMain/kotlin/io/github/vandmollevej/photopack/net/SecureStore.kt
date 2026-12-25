package io.github.vandmollevej.photopack.net

/**
 * A place for small secrets: the password and DSM's id for this phone. On iPhone it is the Keychain, on Android the
 * Android Keystore. It is an interface so that the platform code stays small and the rest can be tested without it.
 * Nothing here may throw: a store that cannot work simply remembers nothing.
 */
interface SecureStore {
    fun read(key: String): String?

    fun write(key: String, value: String)

    fun delete(key: String)
}

/** Remembers nothing beyond the running app. Used by tests, and when a platform store cannot be opened. */
class MemorySecureStore : SecureStore {
    private val values = mutableMapOf<String, String>()

    override fun read(key: String): String? = values[key]

    override fun write(key: String, value: String) {
        values[key] = value
    }

    override fun delete(key: String) {
        values.remove(key)
    }
}
