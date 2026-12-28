plugins {
    id("com.android.application") version "8.13.0"
}

// build-web.sh writes the app's pages and their program here.
val web = layout.projectDirectory.dir("src/main/assets/web")

android {
    namespace = "io.wonderforge.gooey"
    compileSdk = 36

    defaultConfig {
        applicationId = "io.wonderforge.gooey"
        minSdk = 30
        targetSdk = 36
        versionCode = providers.gradleProperty("versionCode").orElse("1").get().toInt()
        versionName = "0.1.$versionCode"
    }

    buildTypes {
        // The test build is an app of its own, so that it and the one from
        // Google Play can be on a phone together.
        debug {
            applicationIdSuffix = ".test"
            versionNameSuffix = "-test"
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    lint {
        warningsAsErrors = true
        // A newer version of a tool is Dependabot's to say.
        disable += setOf("AndroidGradlePluginVersion", "GradleDependency", "OldTargetApi")
    }
}

dependencies {
    testImplementation("junit:junit:4.13.2")
}

val pages = tasks.register("pagesAreBuilt") {
    val program = web.file("program.wasm").asFile
    doLast {
        if (!program.exists()) throw GradleException("Run ./build-web.sh first: the app's pages are not built.")
    }
}
tasks.named("preBuild") { dependsOn(pages) }
