package app.bonfire.data

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** A hub this device is paired with (docs/architecture.md §11). */
data class HubAccount(
    val url: String,
    val hubId: String,
    val hubName: String,
    val deviceId: String,
    val role: String,
    val token: String,
    /** The certificate pin of a self-signed hub (docs/architecture.md §13.1). */
    val pin: String = "",
)

/**
 * The paired hubs, in a file encrypted with a key that never leaves the
 * Android Keystore (docs/architecture.md §13.3).
 */
class AccountStore internal constructor(private val file: File, private val loadKey: () -> SecretKey) {
    constructor(context: Context) : this(File(context.filesDir, "hubs.enc"), ::androidKey)

    fun load(): List<HubAccount> {
        if (!file.exists()) return emptyList()
        return runCatching {
            val arr = JSONArray(String(decrypt(file.readBytes()), Charsets.UTF_8))
            (0 until arr.length()).map { i ->
                val o = arr.getJSONObject(i)
                HubAccount(
                    url = o.getString("url"), hubId = o.getString("hub_id"), hubName = o.optString("hub_name"),
                    deviceId = o.getString("device_id"), role = o.optString("role"), token = o.getString("token"),
                    pin = o.optString("pin"),
                )
            }
        }.getOrDefault(emptyList())
    }

    fun save(accounts: List<HubAccount>) {
        val arr = JSONArray()
        for (a in accounts) {
            arr.put(
                JSONObject().put("url", a.url).put("hub_id", a.hubId).put("hub_name", a.hubName)
                    .put("device_id", a.deviceId).put("role", a.role).put("token", a.token).put("pin", a.pin)
            )
        }
        val tmp = File(file.parentFile, file.name + ".tmp")
        tmp.writeBytes(encrypt(arr.toString().toByteArray(Charsets.UTF_8)))
        check(tmp.renameTo(file)) { "Could not save paired hubs" }
    }

    private fun encrypt(plain: ByteArray): ByteArray {
        val c = Cipher.getInstance(TRANSFORM)
        c.init(Cipher.ENCRYPT_MODE, loadKey())
        return c.iv + c.doFinal(plain)
    }

    private fun decrypt(data: ByteArray): ByteArray {
        val c = Cipher.getInstance(TRANSFORM)
        c.init(Cipher.DECRYPT_MODE, loadKey(), GCMParameterSpec(128, data, 0, IV_SIZE))
        return c.doFinal(data, IV_SIZE, data.size - IV_SIZE)
    }

    private companion object {
        const val KEYSTORE = "AndroidKeyStore"
        const val ALIAS = "bonfire-hubs"
        const val TRANSFORM = "AES/GCM/NoPadding"
        const val IV_SIZE = 12

        fun androidKey(): SecretKey {
            val ks = KeyStore.getInstance(KEYSTORE).apply { load(null) }
            (ks.getKey(ALIAS, null) as? SecretKey)?.let { return it }
            val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, KEYSTORE)
            gen.init(
                KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                    .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                    .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                    .setKeySize(256)
                    .build()
            )
            return gen.generateKey()
        }
    }
}
