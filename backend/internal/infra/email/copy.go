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
	return localized(locale,
		content{"Confirma tu correo", "Solo falta comprobar que esta dirección es tuya. Así podrás recuperar el acceso a tu cuenta cuando lo necesites.", "Verificar correo", fmt.Sprintf("El enlace caduca en %d min. Si no creaste una cuenta, ignora este mensaje.", minutes), "Recibes este correo porque se solicitó verificar esta dirección en Amuniva."},
		content{"Confirm your email", "Let’s make sure this address is yours so you can recover access to your account whenever you need to.", "Verify email", fmt.Sprintf("This link expires in %d min. If you didn’t create an account, ignore this message.", minutes), "You received this email because someone requested verification of this address on Amuniva."})
}

func reset(locale Locale, minutes int) content {
	return localized(locale,
		content{"Elige una nueva contraseña", "Usa el botón para volver a entrar en tu cuenta. Elige una contraseña que no uses en otros sitios.", "Restablecer contraseña", fmt.Sprintf("El enlace caduca en %d min. Si no lo pediste, ignora este correo. Tu contraseña seguirá igual.", minutes), "Recibes este correo porque se solicitó restablecer tu contraseña."},
		content{"Choose a new password", "Use the button to regain access to your account. Choose a password you don’t use anywhere else.", "Reset password", fmt.Sprintf("This link expires in %d min. If you didn’t request it, ignore this email. Your password won’t change.", minutes), "You received this email because someone requested a password reset."})
}

func invitation(locale Locale, v HouseholdInvitationData) content {
	return localized(locale,
		content{"Tienes una invitación", fmt.Sprintf("%s te invita a unirte al hogar «%s». Tus cuentas personales seguirán siendo privadas.", v.InviterName, v.HouseholdName), "Ver invitación", fmt.Sprintf("Vigencia en días: %d. Si no reconoces este hogar, ignora la invitación.", v.ExpiresInDays), "Recibes este correo porque alguien invitó a esta dirección a un hogar."},
		content{"You’re invited", fmt.Sprintf("%s invited you to join “%s”. Your personal accounts will stay private.", v.InviterName, v.HouseholdName), "View invitation", fmt.Sprintf("Days until expiry: %d. If you don’t recognize this household, ignore the invitation.", v.ExpiresInDays), "You received this email because someone invited this address to a household."})
}

func welcome(locale Locale) content {
	return localized(locale,
		content{"Te damos la bienvenida", "Tu correo ya está confirmado. Para empezar, crea una cuenta en tu espacio personal, indica el saldo inicial y registra tu primer gasto.", "Abrir Amuniva", "Cuando quieras compartir gastos, crea un hogar. Tus cuentas personales seguirán siendo privadas.", "Recibes esta bienvenida porque confirmaste tu correo en Amuniva."},
		content{"Welcome to Amuniva", "Your email is confirmed. Start by adding an account in your personal space, entering its opening balance and recording your first expense.", "Open Amuniva", "When you’re ready to share expenses, create a household. Your personal accounts will stay private.", "You received this welcome email because you confirmed your email on Amuniva."})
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
		content{"Confirma tu nuevo correo", "Inicia sesión con tu correo anterior y confirma el cambio. Hasta entonces, seguirás usando tu dirección anterior.", "Confirmar cambio de correo", fmt.Sprintf("El enlace caduca en %d min. Si no pediste el cambio, ignora este mensaje.", minutes), "Recibes este correo porque se solicitó usar esta dirección en Amuniva."},
		content{"Confirm your new email", "Sign in with your previous email and confirm the change. Until then, keep using your previous address.", "Confirm email change", fmt.Sprintf("This link expires in %d min. If you didn’t request this change, ignore this message.", minutes), "You received this email because someone requested to use this address on Amuniva."})
}
func emailChanged(locale Locale, masked string) content {
	return localized(locale,
		content{"Tu correo cambió", "El correo de tu cuenta de Amuniva se cambió a " + masked + ".", "", "Si no fuiste tú, contacta con soporte de inmediato.", "Recibes este aviso de seguridad en tu dirección anterior porque cambió el correo de tu cuenta."},
		content{"Your email changed", "Your Amuniva account email was changed to " + masked + ".", "", "If this wasn’t you, contact support immediately.", "You received this security notice at your previous address because your account email changed."})
}

func betaInvitation(locale Locale, days int) content {
	return localized(locale,
		content{"Te invitamos a la beta privada de Amuniva", "Durante la beta, todo es gratis y sin límites de plan. Más adelante habrá un plan gratuito con topes y un plan Plus.", "Crear mi cuenta", fmt.Sprintf("Usa este correo para registrarte. El enlace es personal, de un solo uso y vence en %d días. Si no esperabas esta invitación, ignórala.", days), "Recibes este mensaje porque el equipo de Amuniva invitó a esta dirección."},
		content{"You’re invited to Amuniva’s private beta", "During the beta, everything is free with no plan limits. Later, there will be a free plan with limits and a Plus plan.", "Create my account", fmt.Sprintf("Register with this email address. Your personal link works once and expires in %d days. If you weren’t expecting this invitation, ignore it.", days), "You received this message because the Amuniva team invited this address."})
}
