plugins {
    id("com.android.application")
}

// The repo's VERSION, shared by every app: "major.minor.patch".
val appVersion = rootProject.file("../VERSION").readText().trim()
val (vMajor, vMinor, vPatch) = appVersion.split('.').map(String::toInt)

// The build number counts the packages (BUILD_NUMBER holds the last one used), so two
// builds of one version are told apart: "1.0.0 (7)". The Makefile passes the next one.
val appBuild = (findProperty("swarmBuild") as String? ?: rootProject.file("BUILD_NUMBER").readText()).trim().toInt()

android {
    namespace = "com.canalpeer.tv"
    compileSdk = 37

    defaultConfig {
        // The code keeps its com.canalpeer.tv package; the installed app is Swarm.
        applicationId = "io.github.imcanar.swarm"
        minSdk = 24
        targetSdk = 34
        versionCode = vMajor * 10_000 + vMinor * 100 + vPatch
        versionName = appVersion
        buildConfigField("int", "BUILD_NUMBER", "$appBuild")
        // ARM only: every phone and Fire TV. x86_64 (emulators on Intel, a few Chromebooks)
        // added a third copy of the core, a third of the APK.
        ndk { abiFilters += listOf("armeabi-v7a", "arm64-v8a") }
    }

    buildFeatures { buildConfig = true }

    // The key lives outside the repo; scripts/publish-android.sh
    // exports these. Losing it means installed copies can no longer be updated.
    signingConfigs {
        create("release") {
            storeFile = System.getenv("CANALPEER_KEYSTORE")?.let(::file)
            storePassword = System.getenv("CANALPEER_KEYSTORE_PASSWORD")
            keyAlias = "canalpeer"
            keyPassword = System.getenv("CANALPEER_KEYSTORE_PASSWORD")
        }
    }
    buildTypes {
        release { signingConfig = signingConfigs.getByName("release") }
    }
}

dependencies {
    implementation(files("libs/mobile.aar"))
    implementation("androidx.core:core:1.19.1")
    implementation("androidx.recyclerview:recyclerview:1.3.0") // already in through media3-ui
    implementation("androidx.media3:media3-exoplayer:1.11.1")
    implementation("androidx.media3:media3-ui:1.11.1")
    // Android has no MP2 decoder (Fire TV neither): channels with MPEG-1 Layer II
    // audio played mute. Jellyfin's build of Media3's FFmpeg audio extension.
    implementation("org.jellyfin.media3:media3-ffmpeg-decoder:1.9.0+1")
    testImplementation("junit:junit:4.13.2")
    // Local unit tests get Android's stub org.json, which throws: the real one.
    testImplementation("org.json:json:20240303")
}
