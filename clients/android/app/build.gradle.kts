plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.android)
    alias(libs.plugins.kotlin.serialization)
}

android {
    namespace = "com.attentiongateway.android"
    compileSdk = 34

    defaultConfig {
        applicationId = "com.attentiongateway.android"
        minSdk = 26          // 通知通道 + 后台执行限制的现代基线；再低机型保活成本过高
        targetSdk = 34       // Android 14：必须声明前台服务类型
        versionCode = 1
        versionName = "0.1.0"

        // 默认服务器地址。真机连局域网里的 server 时在设置页改，不用重新打包。
        buildConfigField("String", "DEFAULT_SERVER_URL", "\"http://192.168.1.2:8787\"")
    }

    buildTypes {
        debug {
            applicationIdSuffix = ".debug"
            versionNameSuffix = "-debug"
        }
        release {
            isMinifyEnabled = false
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    kotlinOptions {
        jvmTarget = "17"
    }

    buildFeatures {
        buildConfig = true
    }

    packaging {
        resources.excludes += setOf("META-INF/LICENSE*", "META-INF/AL2.0", "META-INF/LGPL2.1")
    }

    testOptions {
        // 纯 JVM 单测里 android.* 的静态方法返回默认值，避免「not mocked」。
        // 真正有 Android 语义的逻辑都放在 :core，用不到这一条。
        unitTests.isReturnDefaultValues = true
    }
}

dependencies {
    implementation(project(":core"))

    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.appcompat)
    implementation(libs.androidx.lifecycle.runtime.ktx)

    // 后台被杀后的兜底看门狗：WorkManager 是最不被国产 ROM 针对的调度器之一
    implementation(libs.androidx.work.runtime.ktx)

    implementation(libs.kotlinx.coroutines.android)
    implementation(libs.okhttp)

    // token 加密存储（MasterKey + AES256_GCM）。
    // 用 1.1.0-alpha06 而不是 1.0.0：1.0.0 的 EncryptedSharedPreferences 在
    // Android 12+ 上存在已知的「密钥损坏后无法恢复」问题，alpha06 修了并加了 setKeyScheme。
    implementation(libs.androidx.security.crypto)

    testImplementation(libs.junit)
}
