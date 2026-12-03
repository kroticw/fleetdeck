/// Starting the panel as this process's own child, as cmd/fleetdeck-window does
/// (panelArgs in owner.go): the panel checks its parent is the owner it was
/// given and exits when that owner does.
public enum Panel {
    public static func arguments(ownerPID: Int32, port: Int) -> [String] {
        ["--owner-pid", String(ownerPID), "--port", String(port)]
    }
}
