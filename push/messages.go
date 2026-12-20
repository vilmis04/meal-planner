package push

// The push texts, in each language the app has (i18n/locales). They live here and not in the locale files because the
// server sends them while no page is open; keep them in step with home.draftNotice there.
var planCreatedTexts = map[string]struct{ title, body string }{
	"en": {title: "Your next draft is ready", body: "A new meal plan and its shopping list were made for you. Tap to review it."},
	"lt": {title: "Kitas plano juodraštis paruoštas", body: "Jums sudarytas naujas mitybos planas ir pirkinių sąrašas. Bakstelėkite ir peržiūrėkite."},
}

// PlanCreated is the push for a plan the scheduled job made (H3), in the person's language (English when unknown).
// A tap opens the plan.
func PlanCreated(locale, planID string) Message {
	texts, ok := planCreatedTexts[locale]
	if !ok {
		texts = planCreatedTexts["en"]
	}

	return Message{Title: texts.title, Body: texts.body, URL: "/plans/" + planID, Tag: "plan-created-" + planID}
}
