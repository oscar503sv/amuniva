package email

import (
	"errors"
	"fmt"
)

type FactorNoticeData struct {
	To        string
	Footer    Footer
	Remaining int
}

func factorNotice(kind Kind, locale Locale, remaining int) (content, error) {
	es := content{Note: "Si no fuiste tú, cambia tu contraseña y contacta con soporte de inmediato.", Reason: "Este aviso de seguridad protege tu cuenta de Amuniva."}
	en := content{Note: "If this wasn’t you, change your password and contact support immediately.", Reason: "This security notice helps protect your Amuniva account."}
	switch kind {
	case KindDeletionRequested:
		es.Title, es.Intro = "Cuenta programada para eliminación", "Cerramos todas tus sesiones. Eliminaremos tus datos personales 30 días después de la solicitud. El historial compartido del hogar conservará los movimientos sin tu nombre."
		es.Note = "Para cancelar, escribe a soporte antes de que se cumplan los 30 días. Si no fuiste tú, avísanos de inmediato. Nunca compartas tu contraseña ni tus códigos."
		en.Title, en.Intro = "Account scheduled for deletion", "We signed you out everywhere. We will delete your personal data 30 days after your request. Shared household history will keep transactions without your name."
		en.Note = "To cancel, email support before the 30 days are up. If this wasn't you, contact us immediately. Never share your password or codes."
	case KindTOTPEnabled:
		es.Title, es.Intro = "Verificación en dos pasos activada", "Al iniciar sesión, usa tu contraseña y el código de tu aplicación de autenticación. Guarda los códigos de recuperación en un lugar seguro."
		en.Title, en.Intro = "Two-step verification is on", "Sign in with your password and a code from your authenticator app. Keep your recovery codes in a safe place."
	case KindTOTPDisabled:
		es.Title, es.Intro = "Verificación en dos pasos desactivada", "Ahora puedes iniciar sesión solo con tu contraseña. Cerramos las demás sesiones web."
		en.Title, en.Intro = "Two-step verification is off", "You can now sign in with just your password. We signed you out of other web sessions."
	case KindCodesRegenerated:
		es.Title, es.Intro = "Nuevos códigos de recuperación", "Los códigos anteriores dejaron de funcionar. Guarda los nuevos en un lugar seguro."
		en.Title, en.Intro = "New recovery codes", "Your old codes no longer work. Store the new ones in a safe place."
	case KindRecoveryUsed:
		if remaining < 0 || remaining > 9 {
			return content{}, errors.New("invalid recovery count")
		}
		leftES := fmt.Sprintf("En ese momento quedaban %d códigos de ese grupo.", remaining)
		leftEN := fmt.Sprintf("That left you with %d codes in that set.", remaining)
		if remaining == 1 {
			leftES, leftEN = "En ese momento quedaba 1 código de ese grupo.", "That left you with 1 code in that set."
		}
		es.Title, es.Intro = "Se usó un código de recuperación", "Se usó un código para verificar tu identidad. "+leftES+" Consulta cuántos te quedan ahora en la sección Seguridad de tu perfil."
		en.Title, en.Intro = "A recovery code was used", "A code was used to verify your identity. "+leftEN+" Check Security in your profile to see how many are left now."
	default:
		return content{}, errors.New("invalid security notice")
	}
	return localized(locale, es, en), nil
}
