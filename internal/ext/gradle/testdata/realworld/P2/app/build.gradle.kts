plugins {
    `java-library`
}

val libVersion: String by project

group = "org.example"
version = libVersion

repositories {
    mavenCentral()
}

dependencies {
    implementation("com.google.guava:guava:33.0-jre")
}
