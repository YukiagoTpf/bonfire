package app.bonfire.net

import app.bonfire.data.RelayRoute
import okhttp3.Authenticator
import okhttp3.Credentials
import okhttp3.OkHttpClient
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.Proxy
import java.net.Socket
import java.net.SocketAddress
import java.net.SocketException
import java.nio.channels.SocketChannel
import java.security.KeyStore
import javax.net.SocketFactory
import javax.net.ssl.HostnameVerifier
import javax.net.ssl.SSLPeerUnverifiedException
import javax.net.ssl.SSLSocket
import javax.net.ssl.SSLSocketFactory
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

/**
 * Builds an [OkHttpClient] that connects to a target space through an online
 * relaying hub's HTTPS CONNECT proxy (docs/spaces.md §2.2–2.3):
 *
 * - Outer TLS to proxy P verifies P's cert (pin if set, else system trust + hostname check).
 * - Proxy Basic credentials (`deviceId:token`) are attached solely via [proxyAuthenticator]
 *   (handling both OkHttp's preemptive challenge and HTTP 407), never as normal request
 *   headers, so P's credentials cannot leak inside the tunnel to target S.
 * - Inner TLS to target S reuses [directClient]'s own `sslSocketFactory` and `hostnameVerifier`.
 */
object RelayClient {
    fun systemTrustManager(): X509TrustManager {
        val factory = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).apply {
            init(null as KeyStore?)
        }
        return factory.trustManagers.filterIsInstance<X509TrustManager>().first()
    }

    fun build(
        directClient: OkHttpClient,
        defaultHostnameVerifier: HostnameVerifier,
        route: RelayRoute,
        systemTrust: X509TrustManager? = null,
    ): OkHttpClient {
        val pin = route.proxyPin?.trim()?.takeIf { it.isNotEmpty() }
        val trust = if (pin != null) CertPin.trustManager(pin) else (systemTrust ?: systemTrustManager())
        val verifier = if (pin != null) CertPin.hostnameVerifier(pin) else defaultHostnameVerifier
        val sslFactory = CertPin.sslSocketFactory(trust)
        val socketFactory = TlsProxySocketFactory(
            proxyHost = route.proxyHost,
            proxyPort = route.proxyPort,
            sslSocketFactory = sslFactory,
            hostnameVerifier = verifier,
            verifyHttpsEndpoint = pin == null,
        )
        val credential = Credentials.basic(route.proxyDeviceId, route.proxyToken, Charsets.UTF_8)
        val proxyAuth = Authenticator { _, response ->
            if (response.code != 407) return@Authenticator null
            if (response.request.header("Proxy-Authorization") != null) return@Authenticator null
            response.request.newBuilder()
                .header("Proxy-Authorization", credential)
                .build()
        }
        val proxy = Proxy(Proxy.Type.HTTP, InetSocketAddress.createUnresolved(route.proxyHost, route.proxyPort))
        return directClient.newBuilder()
            .proxy(proxy)
            .socketFactory(socketFactory)
            .proxyAuthenticator(proxyAuth)
            .build()
    }
}

/**
 * Produces sockets that upgrade TCP to TLS on [connect] before OkHttp writes
 * HTTP/1.1 `CONNECT <target> HTTP/1.1` to the HTTPS proxy.
 */
private class TlsProxySocketFactory(
    private val proxyHost: String,
    private val proxyPort: Int,
    private val sslSocketFactory: SSLSocketFactory,
    private val hostnameVerifier: HostnameVerifier,
    private val verifyHttpsEndpoint: Boolean,
) : SocketFactory() {
    override fun createSocket(): Socket =
        DeferredTlsSocket(proxyHost, proxyPort, sslSocketFactory, hostnameVerifier, verifyHttpsEndpoint)

    override fun createSocket(host: String, port: Int): Socket =
        DeferredTlsSocket(proxyHost, proxyPort, sslSocketFactory, hostnameVerifier, verifyHttpsEndpoint).apply {
            connect(InetSocketAddress(host, port), 0)
        }

    override fun createSocket(host: String, port: Int, localHost: InetAddress, localPort: Int): Socket =
        DeferredTlsSocket(proxyHost, proxyPort, sslSocketFactory, hostnameVerifier, verifyHttpsEndpoint).apply {
            bind(InetSocketAddress(localHost, localPort))
            connect(InetSocketAddress(host, port), 0)
        }

    override fun createSocket(host: InetAddress, port: Int): Socket =
        DeferredTlsSocket(proxyHost, proxyPort, sslSocketFactory, hostnameVerifier, verifyHttpsEndpoint).apply {
            connect(InetSocketAddress(host, port), 0)
        }

    override fun createSocket(address: InetAddress, port: Int, localAddress: InetAddress, localPort: Int): Socket =
        DeferredTlsSocket(proxyHost, proxyPort, sslSocketFactory, hostnameVerifier, verifyHttpsEndpoint).apply {
            bind(InetSocketAddress(localAddress, localPort))
            connect(InetSocketAddress(address, port), 0)
        }
}

private class DeferredTlsSocket(
    private val proxyHost: String,
    private val proxyPort: Int,
    private val sslSocketFactory: SSLSocketFactory,
    private val hostnameVerifier: HostnameVerifier,
    private val verifyHttpsEndpoint: Boolean,
) : Socket() {
    private val lock = Any()
    @Volatile private var delegate: Socket = Socket()
    @Volatile private var closedFlag = false

    override fun connect(endpoint: SocketAddress) = connect(endpoint, 0)

    override fun connect(endpoint: SocketAddress, timeout: Int) {
        val raw = synchronized(lock) {
            if (closedFlag) throw SocketException("Socket closed")
            delegate
        }
        raw.connect(endpoint, timeout)
        val port = (endpoint as? InetSocketAddress)?.port?.takeIf { it > 0 } ?: proxyPort
        var tls: SSLSocket? = null
        try {
            val wrapped = sslSocketFactory.createSocket(raw, proxyHost, port, true) as SSLSocket
            tls = wrapped
            wrapped.sslParameters = wrapped.sslParameters.apply {
                // Force HTTP/1.1 ALPN so CONNECT stays HTTP/1.1 even when proxy supports h2.
                applicationProtocols = arrayOf("http/1.1")
                if (verifyHttpsEndpoint) endpointIdentificationAlgorithm = "HTTPS"
            }
            val closedDuringSetup = synchronized(lock) {
                if (closedFlag) {
                    true
                } else {
                    delegate = wrapped
                    false
                }
            }
            if (closedDuringSetup) throw SocketException("Socket closed")
            wrapped.startHandshake()
            if (!hostnameVerifier.verify(proxyHost, wrapped.session)) {
                throw SSLPeerUnverifiedException("Hostname $proxyHost not verified")
            }
        } catch (t: Throwable) {
            runCatching { tls?.close() }
            runCatching { raw.close() }
            throw if (t is IOException) t else IOException(t)
        }
    }

    override fun bind(bindpoint: SocketAddress?) = delegate.bind(bindpoint)

    override fun close() {
        val target = synchronized(lock) {
            closedFlag = true
            delegate
        }
        target.close()
    }

    override fun shutdownInput() = delegate.shutdownInput()
    override fun shutdownOutput() = delegate.shutdownOutput()
    override fun getInputStream(): InputStream = delegate.getInputStream()
    override fun getOutputStream(): OutputStream = delegate.getOutputStream()
    override fun getInetAddress(): InetAddress? = delegate.inetAddress
    override fun getLocalAddress(): InetAddress = delegate.localAddress
    override fun getPort(): Int = delegate.port
    override fun getLocalPort(): Int = delegate.localPort
    override fun getRemoteSocketAddress(): SocketAddress? = delegate.remoteSocketAddress
    override fun getLocalSocketAddress(): SocketAddress? = delegate.localSocketAddress
    override fun getChannel(): SocketChannel? = delegate.channel
    override fun setSoTimeout(timeout: Int) { delegate.soTimeout = timeout }
    override fun getSoTimeout(): Int = delegate.soTimeout
    override fun setTcpNoDelay(on: Boolean) { delegate.tcpNoDelay = on }
    override fun getTcpNoDelay(): Boolean = delegate.tcpNoDelay
    override fun setKeepAlive(on: Boolean) { delegate.keepAlive = on }
    override fun getKeepAlive(): Boolean = delegate.keepAlive
    override fun setReuseAddress(on: Boolean) { delegate.reuseAddress = on }
    override fun getReuseAddress(): Boolean = delegate.reuseAddress
    override fun setSoLinger(on: Boolean, linger: Int) = delegate.setSoLinger(on, linger)
    override fun getSoLinger(): Int = delegate.soLinger
    override fun setSendBufferSize(size: Int) { delegate.sendBufferSize = size }
    override fun getSendBufferSize(): Int = delegate.sendBufferSize
    override fun setReceiveBufferSize(size: Int) { delegate.receiveBufferSize = size }
    override fun getReceiveBufferSize(): Int = delegate.receiveBufferSize
    override fun setTrafficClass(tc: Int) { delegate.trafficClass = tc }
    override fun getTrafficClass(): Int = delegate.trafficClass
    override fun setOOBInline(on: Boolean) { delegate.oobInline = on }
    override fun getOOBInline(): Boolean = delegate.oobInline
    override fun sendUrgentData(data: Int) = delegate.sendUrgentData(data)
    override fun isConnected(): Boolean = delegate.isConnected
    override fun isBound(): Boolean = delegate.isBound
    override fun isClosed(): Boolean = closedFlag || delegate.isClosed
    override fun isInputShutdown(): Boolean = delegate.isInputShutdown
    override fun isOutputShutdown(): Boolean = delegate.isOutputShutdown
}
