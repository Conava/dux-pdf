import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Settings
import qs.DCommon.Widgets
import qs.Services

SettingsPage {
    id: root

    readonly property string repository: "https://github.com/Conava/dux-pdf"
    readonly property string release: Backend.version.match(/^v?(\d+\.\d+)/)?.[1] ?? ""

    DShapeHero {
        id: hero

        readonly property real nameSize: Style.fontSizeDisplayLarge * 0.8

        width: parent?.width ?? 0

        Image {
            readonly property real pixels: width * (Window.window?.devicePixelRatio ?? 1)

            anchors.horizontalCenter: parent.horizontalCenter
            width: Style.buttonHeightS * 2
            height: width
            source: "../../assets/dev.duxlabs.pdf.svg"
            sourceSize: Qt.size(pixels, pixels)
            Accessible.ignored: true
        }

        StyledText {
            width: parent.width
            text: I18n.tr("PDF Viewer", "application name")
            font.pixelSize: hero.nameSize
            font.weight: Style.fontWeightBold
            fontSizeMode: Text.HorizontalFit
            minimumPixelSize: Style.fontSizeXLarge
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.NoWrap
            color: hero.contentColor
        }

        Rectangle {
            anchors.horizontalCenter: parent.horizontalCenter
            width: badge.implicitWidth + Style.spacingL * 2
            height: Style.buttonHeightXXS
            radius: Style.fullRadius(width, height)
            color: Style.primary

            StyledText {
                id: badge

                anchors.centerIn: parent
                text: ("dpdf " + root.release).trim()
                font.pixelSize: Style.fontSizeMedium
                font.weight: Style.fontWeightBold
                color: Style.onPrimary
            }
        }
    }

    SettingsGroup {
        SettingsLinkRow {
            objectName: "settings-github"
            iconName: "code"
            title: "GitHub"
            subtitle: "github.com/Conava/dux-pdf"
            keywords: I18n.tr("source code repository issues", "settings search keywords, space separated")
            url: root.repository
        }
    }

    SettingsCard {
        title: I18n.tr("Runtime", "settings section, what the app runs on")

        SettingsRow {
            objectName: "settings-runtime"
            title: RuntimeInfo.name
            trailingBadge: RuntimeInfo.version
        }

        SettingsRow {
            objectName: "settings-library"
            readonly property bool searchable: RuntimeInfo.library !== ""

            visible: searchable
            title: I18n.tr("Library", "path of a program library")
            subtitle: RuntimeInfo.library
            keywords: I18n.tr("runtime path", "settings search keywords, space separated")
        }
    }

    SettingsCard {
        title: I18n.tr("Core", "settings section, the backend process")

        SettingsRow {
            objectName: "settings-version"
            title: I18n.tr("Version", "version of the app")
            keywords: I18n.tr("release build", "settings search keywords, space separated")
            trailingBadge: Backend.version || "—"
        }

        SettingsRow {
            objectName: "settings-status"
            title: I18n.tr("Status", "whether the backend process answers")
            keywords: I18n.tr("connected offline", "settings search keywords, space separated")
            trailingBadge: Backend.connected ? I18n.tr("Connected", "state of the backend process") : I18n.tr("Offline", "state of the backend process")
            trailingBadgeColor: Backend.connected ? Style.primary : Style.error
        }
    }

    DButton {
        objectName: "settings-license"
        anchors.horizontalCenter: parent?.horizontalCenter
        variant: "text"
        text: I18n.tr("MIT License", "link to the license")
        onClicked: Qt.openUrlExternally(root.repository + "/blob/master/LICENSE")
    }
}
