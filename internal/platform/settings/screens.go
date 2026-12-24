package settings

// The screens a setting lives on in the simple settings (docs/SIMPLE-SETUP.md, "Where each
// setting lives"). Definition.Screen holds one of them; cmd/jarvisd's TestEverySettingHasAScreen
// fails on a definition with none.
const (
	ScreenBrain         = "brain"              // Jarvis's brain
	ScreenBrainModels   = "brain.models"       // Jarvis's brain → Models for each job
	ScreenPrivacy       = "privacy"            // Privacy
	ScreenPhoneLine     = "phone_line"         // Phone line
	ScreenNotifications = "home.notifications" // Your home → Notifications
	ScreenCameras       = "cameras"            // Cameras
	ScreenErrands       = "errands"            // Errands
	ScreenDevices       = "devices"            // Devices and rooms
	ScreenRoutines      = "routines"           // Routines
	ScreenHouseRules    = "home.rules"         // Your home → house rules
	ScreenHome          = "home"               // Your home
	ScreenAccounts      = "accounts"           // Accounts
	ScreenPeople        = "people"             // People
	ScreenUpdates       = "updates"            // Updates and health
	ScreenNone          = "none"               // internal state, never shown
)

// Screens lists every Screen value.
var Screens = []string{ScreenBrain, ScreenBrainModels, ScreenPrivacy, ScreenPhoneLine, ScreenNotifications,
	ScreenCameras, ScreenErrands, ScreenDevices, ScreenRoutines, ScreenHouseRules, ScreenHome, ScreenAccounts,
	ScreenPeople, ScreenUpdates, ScreenNone}
