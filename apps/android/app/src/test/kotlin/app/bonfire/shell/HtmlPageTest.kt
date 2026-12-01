package app.bonfire.shell

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HtmlPageTest {
    @Test
    fun htmlByTypeOrName() {
        assertTrue(isHtml("text/html", "report"))
        assertTrue(isHtml("text/html; charset=utf-8", "report"))
        assertTrue(isHtml("TEXT/HTML", "report"))
        assertTrue(isHtml("application/octet-stream", "report.html"))
        assertTrue(isHtml("", "Report.HTM"))
        assertTrue(isHtml(null, "report.html"))
        assertFalse(isHtml("text/plain", "notes.txt"))
        assertFalse(isHtml("application/pdf", "report.html.pdf"))
        assertFalse(isHtml("text/plain", "html"))
    }

    @Test
    fun anchorsInTheFileStayInThePage() {
        assertEquals(HtmlNav.Allow, htmlNavigation("${HTML_URL}#tab-2", mainFrame = true, userGesture = true))
        assertEquals(HtmlNav.Allow, htmlNavigation("${HTML_URL}#", mainFrame = true, userGesture = false))
        assertEquals(HtmlNav.Allow, htmlNavigation("https://$HTML_HOST#top", mainFrame = true, userGesture = true))
    }

    @Test
    fun otherFilesAndReloadsAreStopped() {
        assertEquals(HtmlNav.Block, htmlNavigation(HTML_URL, mainFrame = true, userGesture = true))
        assertEquals(HtmlNav.Block, htmlNavigation("${HTML_URL}other.html", mainFrame = true, userGesture = true))
        assertEquals(HtmlNav.Block, htmlNavigation("${HTML_URL}?q=1#a", mainFrame = true, userGesture = true))
        assertEquals(HtmlNav.Block, htmlNavigation("${HTML_URL}#a", mainFrame = false, userGesture = true))
        assertEquals(HtmlNav.Block, htmlNavigation("http://$HTML_HOST/#a", mainFrame = true, userGesture = true))
        assertEquals(HtmlNav.Block, htmlNavigation("https://$HTML_HOST:8443/#a", mainFrame = true, userGesture = true))
    }

    @Test
    fun tappedSiteLinksGoToTheBrowser() {
        assertEquals(HtmlNav.Browser, htmlNavigation("https://example.com/docs", mainFrame = true, userGesture = true))
        assertEquals(HtmlNav.Browser, htmlNavigation("HTTP://example.com/", mainFrame = true, userGesture = true))
        // A page that sends itself off without a tap stays.
        assertEquals(HtmlNav.Block, htmlNavigation("https://example.com/", mainFrame = true, userGesture = false))
        // Frames from sites load in place.
        assertEquals(HtmlNav.Allow, htmlNavigation("https://www.youtube.com/embed/x", mainFrame = false, userGesture = false))
        assertEquals(HtmlNav.Allow, htmlNavigation("about:blank", mainFrame = false, userGesture = false))
    }

    @Test
    fun otherSchemesAreStopped() {
        for (url in listOf(
            "file:///data/data/app.bonfire/cache/blobs/x/secret.txt",
            "content://app.bonfire.files/blobs/x/a.png",
            "intent://scan/#Intent;scheme=zxing;end",
            "mailto:me@example.com",
            "tel:123",
            "javascript:alert(1)",
            "data:text/html,<p>hi</p>",
            "about:blank",
            "not a url",
        )) {
            assertEquals(url, HtmlNav.Block, htmlNavigation(url, mainFrame = true, userGesture = true))
        }
        assertEquals(HtmlNav.Block, htmlNavigation("file:///sdcard/a.html", mainFrame = false, userGesture = true))
    }

    @Test
    fun requestsGetTheFileOrSitesOnly() {
        assertEquals(HtmlLoad.Page, htmlRequest(HTML_URL, mainFrame = true))
        assertEquals(HtmlLoad.Block, htmlRequest(HTML_URL, mainFrame = false))
        assertEquals(HtmlLoad.Block, htmlRequest("${HTML_URL}style.css", mainFrame = false))
        assertEquals(HtmlLoad.Block, htmlRequest("${HTML_URL}other.html", mainFrame = true))
        assertEquals(HtmlLoad.Block, htmlRequest("http://$HTML_HOST/", mainFrame = true))
        assertEquals(HtmlLoad.Network, htmlRequest("https://cdn.example.com/lib.js", mainFrame = false))
        assertEquals(HtmlLoad.Network, htmlRequest("http://cdn.example.com/a.png", mainFrame = false))
        assertEquals(HtmlLoad.Block, htmlRequest("file:///android_asset/x.js", mainFrame = false))
        assertEquals(HtmlLoad.Block, htmlRequest("content://app.bonfire.files/blobs/x", mainFrame = false))
    }

    @Test
    fun externalMainFrameRequestsCannotBypassNavigationPolicy() {
        assertEquals(HtmlLoad.Block, htmlRequest("https://example.com/", mainFrame = true))
        assertEquals(HtmlLoad.Block, htmlRequest("https://appassets.androidplatform.net/android.html", mainFrame = true))
        assertEquals(HtmlLoad.Block, htmlRequest(HTML_URL, mainFrame = true, method = "POST"))
        assertEquals(HtmlLoad.Block, htmlRequest("https://test@$HTML_HOST/", mainFrame = true))
    }

    @Test
    fun titleFallsBackToTheFileName() {
        assertEquals("Benchmark report", htmlTitle(" Benchmark report ", "report.html"))
        assertEquals("report.html", htmlTitle(null, "report.html"))
        assertEquals("report.html", htmlTitle("", "report.html"))
        assertEquals("report.html", htmlTitle("$HTML_HOST/", "report.html"))
        assertEquals("report.html", htmlTitle(HTML_URL, "report.html"))
        assertEquals("report.html", htmlTitle("about:blank", "report.html"))
    }
}
