package email

import "fmt"

type content struct {
	Title, Intro, Button, Note, Reason string
}

func localized(locale Locale, es, en content) content {
	if locale == LocaleEN {
		return en
	}
	return es
}

func verification(locale Locale, minutes int) content {
	es := fmt.Sprintf("%d min", minutes)
	en := es
	if minutes == 24*60 {
		es, en = "24 horas", "24 hours"
	}
	return localized(locale,
		content{"Confirma tu correo", "Solo falta comprobar que esta dirección es tuya. Así podrás recuperar el acceso a tu cuenta cuando lo necesites.", "Verificar correo", fmt.Sprintf("El enlace vence en %s. Si no creaste una cuenta, ignora este mensaje.", es), "Recibes este correo porque se solicitó verificar esta dirección en Amuniva."},
		content{"Confirm your email", "Let’s make sure this address is yours so you can recover access to your account whenever you need to.", "Verify email", fmt.Sprintf("This link expires in %s. If you didn’t create an account, ignore this message.", en), "You received this email because someone requested verification of this address on Amuniva."})
}

func reset(locale Locale, minutes int) content {
	return localized(locale,
		content{"Elige una nueva contraseña", "Para recuperar el acceso a tu cuenta, elige una contraseña que no uses en otros sitios.", "Restablecer contraseña", fmt.Sprintf("El enlace caduca en %d min. Si no lo pediste, ignora este correo. Tu contraseña seguirá igual.", minutes), "Recibes este correo porque se solicitó restablecer tu contraseña."},
		content{"Choose a new password", "To get back into your account, choose a password you don’t use anywhere else.", "Reset password", fmt.Sprintf("This link expires in %d min. If you didn’t request it, ignore this email. Your password won’t change.", minutes), "You received this email because someone requested a password reset."})
}

func invitationExpiry(locale Locale, days int) string {
	if locale == LocaleEN {
		if days == 1 {
			return "This invitation expires in 1 day."
		}
		return fmt.Sprintf("This invitation expires in %d days.", days)
	}
	if days == 1 {
		return "La invitación vence en 1 día."
	}
	return fmt.Sprintf("La invitación vence en %d días.", days)
}

func invitation(locale Locale, v HouseholdInvitationData) content {
	return localized(locale,
		content{"Tienes una invitación", fmt.Sprintf("%s te invita a unirte al hogar «%s». Tus cuentas personales seguirán siendo privadas.", v.InviterName, v.HouseholdName), "Ver invitación", invitationExpiry(LocaleES, v.ExpiresInDays) + " Si no reconoces este hogar, ignora la invitación.", "Recibes este correo porque alguien te invitó a su hogar en Amuniva."},
		content{"You’re invited", fmt.Sprintf("%s invited you to join “%s”. Your personal accounts will stay private.", v.InviterName, v.HouseholdName), "View invitation", invitationExpiry(LocaleEN, v.ExpiresInDays) + " If you don’t recognize this household, ignore the invitation.", "You received this email because someone invited you to their household on Amuniva."})
}

func welcome(locale Locale) content {
	return localized(locale,
		content{"Te damos la bienvenida", "Tu correo ya está confirmado. Para empezar, crea una cuenta en tu espacio personal, indica el saldo inicial y registra tu primer gasto.", "Abrir Amuniva", "Cuando quieras compartir gastos, crea un hogar. Tus cuentas personales seguirán siendo privadas.", "Recibes este mensaje porque confirmaste tu correo en Amuniva."},
		content{"Welcome to Amuniva", "Your email is confirmed. Start by adding an account in your personal space, entering its opening balance and recording your first expense.", "Open Amuniva", "When you’re ready to share expenses, create a household. Your personal accounts will stay private.", "You received this message because you verified your email on Amuniva."})
}

func passwordChanged(locale Locale) content {
	return localized(locale,
		content{"Tu contraseña cambió", "Se actualizó la contraseña de tu cuenta de Amuniva.", "", "Si no fuiste tú, abre Amuniva y restablece tu contraseña de inmediato. Contacta con soporte si necesitas ayuda.", "Recibes este aviso de seguridad porque cambió tu contraseña."},
		content{"Your password changed", "Your Amuniva password was updated.", "", "If this wasn’t you, open Amuniva and reset your password immediately. Contact support if you need help.", "You received this security notice because your password changed."})
}

type HouseholdNoticeData struct {
	Action
	HouseholdName, MemberName string
	Preferences               Preferences
	UnsubscribeURL            string
}

func householdNotice(kind Kind, locale Locale, d HouseholdNoticeData) content {
	house, name := d.HouseholdName, d.MemberName
	if name == "" {
		name = "Alguien"
		if locale == LocaleEN {
			name = "Someone"
		}
	}
	var es, en string
	switch kind {
	case KindJoined:
		es, en = "Te uniste a «"+house+"».", "You joined “"+house+"”."
	case KindLeft:
		es, en = "Saliste de «"+house+"».", "You left “"+house+"”."
	case KindRemoved:
		es, en = "Te retiraron de «"+house+"».", "You were removed from “"+house+"”."
	case KindMemberJoined:
		es, en = name+" se unió a «"+house+"».", name+" joined “"+house+"”."
	case KindMemberLeft:
		es, en = name+" salió de «"+house+"».", name+" left “"+house+"”."
	}
	return localized(locale,
		content{"Novedades del hogar", es, "Abrir Amuniva", "Puedes elegir qué avisos recibir en tu perfil.", "Recibes este aviso porque tienes activos los correos del hogar."},
		content{"Household update", en, "Open Amuniva", "You can choose which notices to receive in your profile.", "You received this notice because household emails are enabled."})
}

func unsubscribeLabel(category Category, locale Locale) string {
	switch category {
	case Notification:
		if locale == LocaleEN {
			return "Unsubscribe from household emails"
		}
		return "Dejar de recibir avisos del hogar"
	case Marketing:
		if locale == LocaleEN {
			return "Unsubscribe from marketing emails"
		}
		return "Dejar de recibir correos comerciales"
	default:
		return ""
	}
}

func changeEmail(locale Locale, minutes int) content {
	return localized(locale,
		content{"Confirma tu nuevo correo", "Inicia sesión con tu correo actual para confirmar el cambio. Hasta que lo confirmes, tu dirección seguirá siendo la misma.", "Confirmar cambio de correo", fmt.Sprintf("El enlace caduca en %d min. Si no pediste el cambio, ignora este mensaje.", minutes), "Recibes este correo porque se solicitó usar esta dirección en Amuniva."},
		content{"Confirm your new email", "Sign in with your current email address to confirm the change. Your address will stay the same until you confirm.", "Confirm email change", fmt.Sprintf("This link expires in %d min. If you didn’t request this change, ignore this message.", minutes), "You received this email because someone requested to use this address on Amuniva."})
}
func emailChanged(locale Locale, masked string) content {
	return localized(locale,
		content{"Tu correo cambió", "El correo de tu cuenta de Amuniva se cambió a " + masked + ".", "", "Si no fuiste tú, contacta con soporte de inmediato.", "Recibes este aviso de seguridad en tu dirección anterior porque cambió el correo de tu cuenta."},
		content{"Your email changed", "Your Amuniva account email was changed to " + masked + ".", "", "If this wasn’t you, contact support immediately.", "You received this security notice at your previous address because your account email changed."})
}

func betaInvitation(locale Locale, days int) content {
	return localized(locale,
		content{"Te invitamos a la beta privada de Amuniva", "Durante la beta puedes usar todas las funciones gratis y sin límites de plan. Después podrás elegir entre un plan gratuito con límites y el plan Plus.", "Crear mi cuenta", invitationExpiry(LocaleES, days) + " Regístrate con esta dirección de correo. El enlace es personal y de un solo uso. Si no esperabas la invitación, ignórala.", "Recibes este mensaje porque el equipo de Amuniva te invitó a la beta."},
		content{"You’re invited to Amuniva’s private beta", "All features are free during the beta, with no plan limits. Later, you’ll be able to choose between a free plan with limits and Plus.", "Create my account", invitationExpiry(LocaleEN, days) + " Sign up with this email address. This personal link works only once. If you weren’t expecting the invitation, ignore it.", "You received this message because the Amuniva team invited you to the beta."})
}
