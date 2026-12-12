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

        // Android 没有跨真机普遍正确的默认网关；留空让首次启动显式进入配置路径。
        buildConfigField("String", "DEFAULT_SERVER_URL", "\"\"")
    }

    signingConfigs {
        // 这是公开入库的自用 debug 签名，不是发布签名：任何人构建出的 APK 都用同一证书，
        // 才能互相覆盖安装并保留本机数据。不要把真实上架密钥放进仓库。
        create("selfuseDebug") {
            storeFile = rootProject.file("keystore/selfuse-debug.keystore")
            storePassword = "android"
            keyAlias = "androiddebugkey"
            keyPassword = "android"
        }
    }

    buildTypes {
        debug {
            applicationIdSuffix = ".debug"
            // 自用分发 artifact 就来自 debug variant；versionName 必须和 release tag 对齐，
            // 不能只在文件名里伪装成正式版本。
            signingConfig = signingConfigs.getByName("selfuseDebug")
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

    implementation(libs.kotlinx.coroutines.android)
    implementation(libs.okhttp)

    // token 加密存储（MasterKey + AES256_GCM）。
    // 用 1.1.0 稳定版而不是 1.0.0：1.0.0 的 EncryptedSharedPreferences 在
    // Android 12+ 上存在已知的「密钥损坏后无法恢复」问题，1.1.x 修了并加了 setKeyScheme。
    implementation(libs.androidx.security.crypto)

    testImplementation(libs.junit)
}
