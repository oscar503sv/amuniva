package email

import "errors"

const KindPlus Kind = "plus"

type PlusData struct {
	Action
	Event, Deadline string
}

func plusNotice(locale Locale, data PlusData) (content, error) {
	titles := map[string][2]string{
		"plus.receipt": {"Confirmamos tu pago de Plus", "Your Plus payment is confirmed"},
		"plus.week":    {"Tu período Plus vence en una semana", "Your Plus period ends in a week"},
		"plus.day":     {"Tu período Plus vence mañana", "Your Plus period ends tomorrow"},
		"plus.expiry":  {"Tu período Plus acaba de vencer", "Your Plus period just ended"},
	}
	title, ok := titles[data.Event]
	if !ok || data.Deadline == "" {
		return content{}, errors.New("invalid Plus event")
	}
	return localized(locale,
		content{title[0], "Fin del período pagado · " + data.Deadline, "Ver mi plan", "No se renueva solo. Al vencer tienes tres días de gracia para renovar. El nuevo período cuenta desde el vencimiento. Después vuelves a Free sin perder datos.", "Recibes este aviso por tu compra de Amuniva Plus."},
		content{title[1], "End of paid period · " + data.Deadline, "View my plan", "There is no automatic renewal. After expiry you have three days of grace to renew. The new period starts at the expiry date. Then you return to Free without losing data.", "You received this notice because you purchased Amuniva Plus."}), nil
}
