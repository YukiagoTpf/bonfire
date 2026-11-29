package app.bonfire.net

import okhttp3.OkHttpClient
import java.security.MessageDigest
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import javax.net.ssl.HostnameVerifier
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocketFactory
import javax.net.ssl.X509TrustManager

/**
 * Trusts a self-signed hub by its certificate pin, which came with the
 * pairing code (docs/architecture.md §13.1). Hubs without a pin get the
 * system's usual checks.
 */
object CertPin {
    /** "sha256:" and the hex SHA-256 of the certificate's DER bytes, as firelink prints it. */
    fun of(der: ByteArray): String =
        "sha256:" + MessageDigest.getInstance("SHA-256").digest(der).joinToString("") { "%02x".format(it) }

    fun valid(s: String): Boolean = Regex("sha256:[0-9a-f]{64}").matches(s)

    fun trustManager(pin: String): X509TrustManager = object : X509TrustManager {
        override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) =
            throw CertificateException("not for clients")

        override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) {
            if (chain.isEmpty() || of(chain[0].encoded) != pin) {
                throw CertificateException("the hub's certificate is not the one it was paired with")
            }
        }

        override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
    }

    /** The name check is the pin again: the address may be any the hub has. */
    fun hostnameVerifier(pin: String): HostnameVerifier = HostnameVerifier { _, session ->
        runCatching { of(session.peerCertificates[0].encoded) == pin }.getOrDefault(false)
    }

    fun sslSocketFactory(trust: X509TrustManager): SSLSocketFactory =
        SSLContext.getInstance("TLS").apply { init(null, arrayOf(trust), null) }.socketFactory

    /** base, trusting only the certificate with this pin; its name and dates do not matter. */
    fun client(base: OkHttpClient, pin: String): OkHttpClient {
        val trust = trustManager(pin)
        return base.newBuilder().sslSocketFactory(sslSocketFactory(trust), trust).hostnameVerifier(hostnameVerifier(pin)).build()
    }
}
