import Foundation
import UserNotifications

/// When the app's provisioning profile expires, after which iOS won't
/// launch it until it's installed again. Under free personal-team
/// provisioning that's 7 days after the install (see README.md).
enum Signing {
    /// How long before expiry the app starts warning.
    static let warningWindow: TimeInterval = 24 * 60 * 60

    /// The profile's `ExpirationDate`, or nil with no profile to read
    /// (a Simulator build, or one distributed through the App Store).
    static let expiration: Date? = {
        guard let url = Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision"),
              let data = try? Data(contentsOf: url) else { return nil }
        return expiration(fromProfile: data)
    }()

    /// Reads `ExpirationDate` from a provisioning profile: a CMS-signed
    /// envelope around a plain XML property list, which is decoded
    /// as is, without checking the signature.
    static func expiration(fromProfile data: Data) -> Date? {
        guard let start = data.range(of: Data("<?xml".utf8)),
              let end = data.range(of: Data("</plist>".utf8), in: start.lowerBound..<data.endIndex),
              let plist = try? PropertyListSerialization.propertyList(
                  from: data[start.lowerBound..<end.upperBound], format: nil) as? [String: Any]
        else { return nil }
        return plist["ExpirationDate"] as? Date
    }

    /// Whether to warn at `now`: expiry is within `warningWindow`.
    static func expiresSoon(at now: Date = .now) -> Bool {
        guard let expiration else { return false }
        return expiration.timeIntervalSince(now) < warningWindow
    }

    private static let reminderID = "signing-expiry"

    /// Schedules a local notification `warningWindow` before expiry, so
    /// the warning arrives even when the app isn't running. Asks for
    /// permission the first time. Called on every launch and return to
    /// the foreground: the fixed identifier replaces the last reminder,
    /// so a reinstall (a new profile, a later expiry) moves it as soon as
    /// the app next runs. With no profile, the time already past, or
    /// permission refused, it schedules nothing (the banner still shows).
    static func scheduleReminder() async {
        let center = UNUserNotificationCenter.current()
        center.removePendingNotificationRequests(withIdentifiers: [reminderID])
        guard let expiration else { return }
        let fireDate = expiration.addingTimeInterval(-warningWindow)
        guard fireDate > .now else { return }
        guard (try? await center.requestAuthorization(options: [.alert, .sound])) == true else { return }

        let content = UNMutableNotificationContent()
        content.title = "orgtd stops opening in 24 hours"
        content.body = "Its signature expires \(expiration.formatted(date: .abbreviated, time: .shortened)). Install it again from your computer (scripts/install-ios.sh, or Run in Xcode); its data is kept."
        content.sound = .default
        let when = Calendar.current.dateComponents([.year, .month, .day, .hour, .minute, .second], from: fireDate)
        let request = UNNotificationRequest(
            identifier: reminderID, content: content,
            trigger: UNCalendarNotificationTrigger(dateMatching: when, repeats: false))
        try? await center.add(request)
    }

    /// Whether the reminder can be delivered: false when notifications
    /// for the app are off (refused, or turned off in Settings).
    static func remindersAllowed() async -> Bool {
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        return settings.authorizationStatus == .authorized || settings.authorizationStatus == .provisional
    }
}
