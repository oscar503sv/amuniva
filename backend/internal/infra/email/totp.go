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
		es.Title, es.Intro = "Se usó un código de recuperación", fmt.Sprintf("Se usó un código para verificar tu identidad. El número de códigos disponibles en ese lote bajó a %d. Puedes consultar el estado actual en la sección Seguridad de tu perfil.", remaining)
		en.Title, en.Intro = "A recovery code was used", fmt.Sprintf("A code was used to verify your identity. The number of available codes in that set dropped to %d. Check Security in your profile for the current status.", remaining)
	default:
		return content{}, errors.New("invalid security notice")
	}
	return localized(locale, es, en), nil
}
