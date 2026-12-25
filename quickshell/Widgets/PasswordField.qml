import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

DTextField {
    width: parent?.width ?? Style.fieldDefaultWidth
    outlined: true
    echoMode: TextInput.Password
    showPasswordToggle: true
    labelText: I18n.tr("Password", "label for a password input")
}
