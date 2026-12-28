package main

import "strings"

// uiLang is the language the app speaks: "es" on a Spanish system, "en"
// anywhere else. It is set once at start (useLanguage); tests keep English.
var uiLang = "en"

// Texts shown outside the player and the launcher page. The player's own are
// in player.go, the launcher's in launcher_text.go.
var (
	txtNotALink        = "That is not a content ID or acestream:// link."
	txtUnnamed         = "Unnamed · "
	txtJustNow         = "just now"
	txtMinAgo          = "%d min ago"
	txtHoursAgo        = "%d h ago"
	txtYesterday       = "yesterday"
	txtDaysAgo         = "%d days ago"
	txtUpdatedTo       = "Updated to Swarm %s"
	txtAvailable       = "Swarm %s is available"
	txtAvailablePressU = "Swarm %s is available — press U to download"
	txtWillInstall     = "Swarm %s will be installed when you close the app."
	txtCannotPrepare   = "Swarm could not prepare its player."
	txtCannotStart     = "Swarm could not start its player."
	txtOpenLinks       = "Open acestream:// links with Swarm?"
)

// langOf reads a locale name ("es_ES.UTF-8", "es-419", "en-US") as the
// language the app speaks.
func langOf(locale string) string {
	l := strings.ToLower(strings.TrimSpace(locale))
	if l == "es" || strings.HasPrefix(l, "es_") || strings.HasPrefix(l, "es-") || strings.HasPrefix(l, "es.") {
		return "es"
	}
	return "en"
}

// useLanguage makes the app speak lang: Spanish replaces the English texts.
func useLanguage(lang string) {
	if lang != "es" {
		return
	}
	uiLang = "es"
	// The same wording as the Android app's values-es/strings.xml.
	txtIdle = "Abre un enlace acestream:// desde tu navegador,\no pulsa Ctrl+V / ⌘V para pegar uno."
	txtResolving = "Buscando el canal…"
	txtSearching = "Buscando peers… (%d conectados)"
	txtUnsigned = "Este canal no lleva firma: su vídeo no se comprueba contra el origen."
	txtLoading = "Cargando…"
	txtStalled = "La emisión se ha parado. Esperando a que vuelva…"
	txtReconnecting = "Reconectando… (%d conectados)"
	txtPaused = "En pausa · pulsa Espacio para continuar"
	txtNotFound = "Este canal no existe o ya no se está emitiendo."
	txtNoNetwork = "Sin conexión a internet."
	txtNoPeers = "Ahora mismo nadie está emitiendo este canal."
	txtNoSpace = "No hay espacio libre suficiente para reproducir esta película."
	txtBadLink = "Este enlace no es válido."
	txtPressBack = "Pulsa Esc para volver, o abre otro enlace."
	txtInfo = "%d conectados · %d cortes · %d s en búfer · v%s"
	txtLive = "En directo"
	txtVpnFailed = "WARP no ha podido conectar. Prueba Automática o Desactivada en Ajustes."
	txtViaWarp = " · vía WARP"
	txtEngineBusy = "El puerto 6878 está en uso: cierra antes Ace Stream."

	txtNotALink = "Eso no es un ID de contenido ni un enlace acestream://."
	txtUnnamed = "Sin nombre · "
	txtJustNow = "ahora"
	txtMinAgo = "hace %d min"
	txtHoursAgo = "hace %d h"
	txtYesterday = "ayer"
	txtDaysAgo = "hace %d días"
	txtUpdatedTo = "Actualizado a Swarm %s"
	txtAvailable = "Swarm %s está disponible"
	txtAvailablePressU = "Swarm %s está disponible: pulsa U para descargarla"
	txtWillInstall = "Swarm %s se instalará cuando cierres la app."
	txtCannotPrepare = "Swarm no ha podido preparar su reproductor."
	txtCannotStart = "Swarm no ha podido iniciar su reproductor."
	txtOpenLinks = "¿Abrir los enlaces acestream:// con Swarm?"
}
