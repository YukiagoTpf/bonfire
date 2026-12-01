import org.gradle.api.file.FileSystemOperations
import org.gradle.process.ExecOperations
import javax.inject.Inject

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.wire)
}

// Pushes need your own Firebase project: put its google-services.json here
// (docs/deploy.md). Without it the app builds and runs without pushes.
if (file("google-services.json").exists()) {
    apply(plugin = libs.plugins.google.services.get().pluginId)
}

// The build number is the number of commits, so every release is newer
// than the last (docs/architecture.md §14.3); `bonfire release` counts the
// same way.
fun git(vararg args: String) = providers.exec {
    commandLine("git", *args)
    isIgnoreExitValue = true
}.standardOutput.asText.map { it.trim() }
val buildNumber = providers.gradleProperty("bonfire.build").orElse(git("rev-list", "--count", "HEAD"))
    .map { it.toIntOrNull() ?: 1 }
val commit = git("rev-parse", "--short", "HEAD")

// Releases install over the app on phones, so they must always be signed
// with the same key (docs/deploy.md). Keep it out of the repository and
// point to it from ~/.gradle/gradle.properties: bonfire.signing.storeFile,
// .storePassword, .keyAlias, .keyPassword. Debug builds use it too, so
// that one can be installed over the other.
val signingStore = providers.gradleProperty("bonfire.signing.storeFile").orNull

android {
    namespace = "app.bonfire"
    compileSdk = 37

    defaultConfig {
        // Your Firebase app must use the same id; override it in
        // ~/.gradle/gradle.properties or with -Pbonfire.applicationId=...
        applicationId = providers.gradleProperty("bonfire.applicationId").getOrElse("app.bonfire")
        minSdk = 29
        targetSdk = 37
        versionCode = buildNumber.get()
        versionName = "0.1.0"
        buildConfigField("String", "COMMIT", "\"${commit.get()}\"")
    }

    signingConfigs {
        if (signingStore != null) {
            create("release") {
                storeFile = file(signingStore)
                storePassword = providers.gradleProperty("bonfire.signing.storePassword").get()
                keyAlias = providers.gradleProperty("bonfire.signing.keyAlias").get()
                keyPassword = providers.gradleProperty("bonfire.signing.keyPassword").get()
            }
        }
    }

    buildTypes {
        release {
            signingConfig = signingConfigs.findByName("release")
            // Updates download the APK; shrinking takes it from about 50 MB
            // (mostly unused icons) to a few.
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
        }
        debug {
            signingConfigs.findByName("release")?.let { signingConfig = it }
        }
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_21
        targetCompatibility = JavaVersion.VERSION_21
    }
}

kotlin {
    jvmToolchain(21)
}

abstract class BundleAndroidWeb @Inject constructor(
    private val processes: ExecOperations,
    private val files: FileSystemOperations,
) : DefaultTask() {
    @get:Internal abstract val web: DirectoryProperty
    @get:InputFiles @get:PathSensitive(PathSensitivity.RELATIVE) abstract val webInputs: ConfigurableFileCollection
    @get:InputDirectory @get:Optional @get:PathSensitive(PathSensitivity.RELATIVE) abstract val prebuilt: DirectoryProperty
    @get:Input abstract val placeholder: Property<Boolean>
    @get:OutputDirectory abstract val assets: DirectoryProperty

    @TaskAction
    fun bundle() {
        val destination = assets.get().asFile
        if (placeholder.get()) {
            files.sync {
                into(destination)
            }
            val empty = destination.resolve("web/android.html")
            empty.parentFile.mkdirs()
            empty.writeText("")
            return
        }
        val dist = prebuilt.orNull?.asFile ?: web.get().asFile.let { projectDir ->
            if (!projectDir.resolve("node_modules").isDirectory) processes.exec {
                workingDir(projectDir)
                commandLine("npm", "ci")
            }
            processes.exec {
                workingDir(projectDir)
                commandLine("npm", "run", "build:android")
            }
            projectDir.resolve("dist-android")
        }
        check(dist.resolve("android.html").isFile) { "Android WebView assets must include android.html" }
        files.sync {
            from(dist) { into("web") }
            into(destination)
        }
    }
}

val androidDist = providers.gradleProperty("bonfire.webDist")
val unitOnly = gradle.startParameter.taskNames.let { requested ->
    requested.isNotEmpty() && requested.all { it.substringAfterLast(':').matches(Regex("test(?:[A-Z][A-Za-z]*UnitTest)?")) }
}
val webProject = layout.projectDirectory.dir("../../web")
val bundleAndroidWeb = tasks.register<BundleAndroidWeb>("bundleAndroidWeb") {
    web.set(webProject)
    placeholder.set(unitOnly)
    if (!unitOnly) {
        if (androidDist.isPresent) prebuilt.set(layout.dir(androidDist.map { file(it) }))
        else webInputs.from(webProject.asFileTree.matching {
            exclude("node_modules/**", "dist*/**", "coverage/**", ".vite/**")
        })
    }
    assets.set(layout.buildDirectory.dir("generated/androidWebAssets"))
}
androidComponents.onVariants { variant ->
    variant.sources.assets?.addGeneratedSourceDirectory(bundleAndroidWeb, BundleAndroidWeb::assets)
}

// Protocol classes from the shared definitions (docs/protocol.md §2.1).
wire {
    sourcePath {
        srcDir("../../../proto")
    }
    kotlin {}
}

dependencies {
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    // Play services bring fragment 1.1; the permission request needs 1.3+.
    implementation(libs.androidx.fragment)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.process)
    implementation(libs.androidx.window)
    implementation(libs.androidx.webkit)
    implementation(libs.androidx.splashscreen)
    implementation(libs.gson)
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.ui.tooling.preview)
    implementation(libs.compose.material3)
    implementation(libs.compose.material.icons)
    implementation(libs.okhttp)
    implementation(libs.media3.exoplayer)
    implementation(libs.media3.ui)
    implementation(libs.media3.datasource.okhttp)
    implementation(libs.wire.runtime)
    implementation(libs.coroutines.android)
    implementation(platform(libs.firebase.bom))
    implementation(libs.firebase.messaging)
    implementation(libs.code.scanner)
    // Drawing pairing links as QR codes (docs/protocol.md §9.7).
    implementation(libs.zxing.core)
    implementation(libs.markdown.m3)
    // The home-screen widget (docs/m4.md).
    implementation(libs.glance.appwidget)
    debugImplementation(libs.compose.ui.tooling)
    testImplementation(libs.junit)
    testImplementation(libs.coroutines.test)
    testImplementation(libs.json)
}
