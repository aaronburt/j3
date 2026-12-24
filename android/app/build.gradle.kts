plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}

// A release passes its run number and tag, so each one installs over the last.
val buildNumber = providers.environmentVariable("JAMMY_VERSION_CODE").orNull?.toInt() ?: 2
// The last change to android/, which tells the app whether a release differs from it.
val androidCommit = providers.environmentVariable("JAMMY_ANDROID_COMMIT").orNull.orEmpty()
// Where the app looks for releases. Only the emulator test changes these.
val releasesUrl = providers.environmentVariable("JAMMY_UPDATE_URL").orNull
    ?: "https://api.github.com/repos/aaronburt/j3/releases/latest"
val assetsUrl = providers.environmentVariable("JAMMY_UPDATE_ASSETS").orNull
    ?: "https://github.com/aaronburt/j3/releases/download/"
val keystorePath = providers.environmentVariable("ANDROID_KEYSTORE_PATH").orNull

android {
    namespace = "dev.aaronburt.jammy"
    compileSdk {
        version = release(37) { minorApiLevel = 1 }
    }

    defaultConfig {
        applicationId = "dev.aaronburt.jammy"
        minSdk = 26
        targetSdk = 36
        versionCode = buildNumber
        versionName = providers.environmentVariable("JAMMY_VERSION_NAME").orNull?.removePrefix("v") ?: "dev"
        buildConfigField("String", "ANDROID_COMMIT", "\"$androidCommit\"")
        buildConfigField("String", "UPDATE_URL", "\"$releasesUrl\"")
        buildConfigField("String", "UPDATE_ASSETS", "\"$assetsUrl\"")
    }

    signingConfigs {
        if (keystorePath != null) {
            create("release") {
                storeFile = file(keystorePath)
                storePassword = System.getenv("ANDROID_KEYSTORE_PASSWORD")
                keyAlias = System.getenv("ANDROID_KEYSTORE_ALIAS")
                keyPassword = System.getenv("ANDROID_KEY_PASSWORD")
            }
        }
    }

    buildTypes {
        debug { applicationIdSuffix = ".debug" }
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"))
            signingConfig = signingConfigs.findByName("release")
        }
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    testOptions { unitTests { isIncludeAndroidResources = true } }
}

dependencies {
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.material3)
    implementation(libs.compose.icons)
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.okhttp)
    implementation(libs.serialization.json)
    implementation(libs.coroutines.android)
    implementation(libs.markdown)
    debugImplementation(libs.compose.ui.test.manifest)

    testImplementation(platform(libs.compose.bom))
    testImplementation(libs.junit)
    testImplementation(libs.okhttp.mockwebserver)
    testImplementation(libs.compose.ui.test.junit4)
    testImplementation(libs.robolectric)
    testImplementation(libs.roborazzi)
    testImplementation(libs.roborazzi.compose)
}

tasks.withType<Test>().configureEach {
    // Screenshot tests write PNGs under build/screenshots.
    systemProperty("roborazzi.test.record", "true")
}
