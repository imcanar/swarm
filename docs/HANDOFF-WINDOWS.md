# Traspaso de la sesión de Windows

Este documento recoge el trabajo de la sesión de Claude Code en Windows (8–10 dic 2026) para que la sesión del Mac lo continúe.
Todo está en la rama `windows-handoff`. Se creó desde `861de9d` (Release 1.9.0) con lo que había en la rama local `channel-lists`, que nunca tuvo commits propios.
**No incluye la nueva marca Swarm**: al juntarla con `swarm-brand` habrá conflictos en los textos y nombres que tocan las dos ramas.

> **Estado actual (10 dic 2026, desde el Mac):** este documento describe la rama tal como salió de Windows. Desde entonces:
> - La rama se juntó con `swarm-brand`, la rama de trabajo de ahora. De `windows-handoff` solo se tomó este documento: su código era el del zip, que ya estaba en los commits `d9dd77a` y `61811c8`.
> - **iOS ya compila** y funciona en el simulador y en un iPhone real. Además tiene **Picture in Picture**: `FrameSink.swift` y `Bridging.h`, más `UIBackgroundModes: audio`.
> - **La marca Swarm** está aplicada en todas las apps:
>   - ids `io.github.imcanar.swarm`;
>   - `Swarm.exe` / `Swarm.app` / `swarm.desktop`;
>   - carpeta de datos `%LOCALAPPDATA%\Swarm` (mpv) y `%APPDATA%\Swarm`.
>   Las rutas de datos de la sección 4 que dicen `canalpeer` son las de antes. La marca, los colores y cómo se regeneran los iconos están en `brand/README.md`.
> - **El changelog empieza de cero en Swarm 1.0.0**, y `VERSION` es 1.0.0. La entrada 1.0.0 ya recoge las listas y el panel de canales.
> - **Las actualizaciones** se buscan en las releases de GitHub de `imcanar/swarm`. La actualización automática del escritorio está desactivada (`updateKey` vacío) hasta que Swarm tenga su propia clave de firma.

En el texto, "el lanzador" es la ventana de inicio del programa de escritorio (`desktop/launcher.html`) y "el panel" es la lista de canales dentro del reproductor mpv (`desktop/controls.lua`).

---

## 1. Qué se ha hecho, por plataforma

### Núcleo (`core/`)

| Cambio | Archivos | Por qué |
|---|---|---|
| **Límite de subida** (normal / limitado a 125 kB/s / no compartir): un cubo de tokens por enjambre; en modo "no compartir" no se manda UNCHOKE y se ignoran las peticiones. En películas (anacrolix) usa `NoUpload`/`UploadRateLimiter`. | `ace/upload.go` (+test), `ace/peer.go`, `ace/coordinator.go`, `mobile/upload.go`, `mobile/session.go`, `mobile/vod.go` | El usuario quería controlar cuánto comparte. Ojo: "no compartir" deja de subir, pero los trackers y los peers siguen viendo la IP. |
| **Estadísticas desactivables**: `stats.SetEnabled(false)` hace que `Open` y `report` no hagan nada, y ni siquiera se crea el install-id. | `stats/stats.go`, `mobile/stats.go` (`SetStats`) | Privacidad, a elección del usuario. |
| **Aviso de canal sin firma**: `Status.Unsigned` es true cuando el descriptor no trae clave pública. | `mobile/session.go` | Avisar de que el vídeo no se comprueba contra la fuente. |
| **Scrape de tracker** (BEP15, action 2): cuenta seeders+leechers sin anunciarse. | `ace/tracker.go` (+test) | Para el punto verde/rojo de señal por canal. |
| **Sonda de canales**: `ProbeJSON(cacheDir, idsJSON)` resuelve cada id, agrupa por tracker y hace scrape en lotes de 70. Devuelve -1 si no se sabe. | `mobile/probe.go` (+test) | La usan el escritorio y el iPhone. |
| **`Normalize` movido a `core/ace/input.go`**; `mobile/normalize.go` solo lo envuelve. | `ace/input.go`, `mobile/normalize.go` | `core/lists` lo necesita y no puede importar `mobile` (mobile importa lists). |
| **Paquete compartido `core/lists`**: listas, descarga de listas, guía EPG, señal, enlace de logo, descarga de logo y copia de seguridad. Se movió desde `desktop/` para que el iPhone use el mismo código. | `lists/*.go` (+tests) | Una sola implementación para escritorio e iOS (y Android en el futuro). |
| **API para móviles**: `mobile.Lists(dataDir, requestJSON)`, `LoadLists`, `LogoLink`, `Logo(link) []byte`. `init()` conecta `lists.Probe = ProbeJSON`. | `mobile/lists.go` | Para gomobile/Swift. |
| **Arreglos de tests en Windows**: disco lleno por plataforma y finales de línea CRLF en `resolve_test`. | `mobile/diskfull_*_test.go`, `mobile/resolve_test.go` | Fallaban en Windows antes de tocar nada. |

**El paquete `core/lists`** responde a peticiones JSON en `Reply(dir, request)`. Cada petición es un objeto con una sola clave:

| Petición | Qué hace |
|---|---|
| `{"parse": texto}` | Lee una lista M3U o de líneas sueltas: `group-title`, `#EXTGRP`, `tvg-logo`, `tvg-id`, `url-tvg`/`x-tvg-url` y `#PLAYLIST`. |
| `{"save": listas}` | Limpia y guarda `lists.json` de forma atómica. Límites: 200 listas, 5000 canales por lista, nombres de 120 caracteres. La lista de favoritos va siempre primera y sin enlace. |
| `{"fetch": enlace}` y luego `{"poll": ticket}` | Descarga una lista en segundo plano, hasta 8 MB. |
| `{"guide": …}` | La guía XMLTV: comprimida en gzip o zip, cuenta canales y programas, y detecta lo que no es una guía (ver abajo). Se guarda en `epg/` y se renueva cada 6 h. |
| `{"status": ids}` | La señal de cada canal, refrescada cada 3 min. |
| `{"export": true}` | Devuelve una copia con todas las listas: `{"kind":"canalpeer-lists","version":1,"saved":…,"lists":[…]}`. |
| `{"restore": texto}` | Junta una copia con las listas que ya hay (ver abajo). |

- **Lo que la guía detecta y explica** (en vez de fallar sin más): una página HTML, un puntero de Git LFS (y lo sigue a `media.githubusercontent.com`), xz, bzip2, JSON, un archivo vacío, un archivo de configuración de WebGrab+Plus, y XML con errores, indicando la línea.
- **Cómo se junta una copia al restaurar**: una lista con el mismo nombre (sin distinguir mayúsculas) recibe solo los canales que le faltan; los favoritos se juntan con los favoritos; el resto de listas se añaden al final. No se borra nada. También acepta un `lists.json` pelado.
- **Enlaces** (`rawLink`):
  - de GitHub: `blob` pasa a `raw`;
  - de IPFS (`inbrowser.link`/`.dev`, `dweb.link`, `ipfs.io`): pasan a `ipfs.filebase.io`, con `4everland.io` de reserva. `dweb.link`, `ipfs.io` y `w3s.link` ya solo funcionan en navegadores: a los programas les responden 429 o 403.
- **Logos de Wikimedia en SVG**: se piden como miniatura PNG.

### Windows / escritorio (`desktop/`)

| Cambio | Archivos | Por qué |
|---|---|---|
| **Listas de canales en el lanzador**: crear, renombrar, borrar, importar (texto, archivo o enlace), actualizar desde su enlace, poner o quitar el enlace (⋯ → Enlace…), copiar como M3U, buscar y reordenar (↑ dentro del grupo). | `launcher.html`, `lists.go` (envoltorio de `core/lists`), `launch*.go` (`cpLists`, `cpSetting`) | Petición principal del usuario. |
| **El nombre de la lista sale del enlace**: `#PLAYLIST`, o el nombre del archivo, o el dominio. | `core/lists/fetch.go` | Petición del usuario. |
| **Grupos plegables** (cerrados por defecto; se recuerdan en `localStorage` `cpGroups`); los grupos repetidos se juntan sin distinguir mayúsculas. | `launcher.html`, `core/lists` `GroupOrder` | Petición del usuario. |
| **Favoritos**: la estrella de cada fila y de Recientes crea la lista "★ Favoritos", que va siempre primera y desaparece cuando se queda vacía. | `launcher.html`, `core/lists` | Petición del usuario. |
| **Guía EPG**: la línea "ahora" con su barra de progreso en cada fila y el título entero. ⋯ → Guía… pone el enlace de la guía. | `launcher.html`, `core/lists/epg.go` | Petición del usuario. |
| **Logos**: `tvg-logo` en el lanzador. Si el `<img>` falla, el programa lo descarga él mismo (`{"logos":[…]}`). Admite WebP (`golang.org/x/image v0.12.0`). | `logo.go`, `launcher.html` | Petición del usuario. |
| **Señal**: un punto verde o rojo por canal; al pasar el ratón por el logo dice cuánta gente está conectada. | `launcher.html`, `core/lists/status.go` | Petición del usuario. |
| **⋯ → Información de la lista**: un resumen con canales, nombres, logos (y de qué dominios), tvg-id, repetidos, grupos, cobertura de la guía, enlace y señal. | `launcher.html` | Para diagnosticar por qué una lista no muestra logos o guía. |
| **Panel de canales dentro del reproductor**: la tecla `c` o el botón de lista lo abre. Tiene logos (`overlay-add` con BGRA de 56 px), el programa actual con varias líneas, señal y grupos plegables. Se maneja con ↑↓, Enter y ←→, y con clic. RePág/AvPág cambian de canal. | `controls.lua`, `panel.go`, `player.go`, `input.conf`, `mpv.go` | Petición del usuario: que al abrir el reproductor no desaparezcan los canales. |
| **Español**: el lanzador, el reproductor y `controls.lua` (con `--script-opts=canalpeer-lang=es`). Se elige según el idioma del sistema (`GetUserDefaultUILanguage` en Windows; `LANG`/`AppleLanguages` en los demás). | `lang*.go`, `launcher_text.go` (mapas EN/ES con las mismas claves; `TestLauncherTextKeys` falla si una clave no se usa) | Petición del usuario. |
| **Ajustes ⚙**: compartir (normal/limitado/no), estadísticas (sí/no) y copia de las listas (Exportar/Importar). | `launcher.html`, `settings.go`, `main.go` | Lo pidió el usuario. |
| **Copia de las listas**: Exportar escribe `canalpeer-lists-AAAA-MM-DD.json` (`-2`, `-3`… si el nombre ya existe) en Descargas, o en la carpeta personal si no hay Descargas; lo hace Go, porque WKWebView y WebKitGTK no descargan blobs. Importar lee el archivo en la página y manda `{"restore": …}`. | `lists.go` (`writeBackup`), `launcher.html` | Para pasar las listas de un dispositivo a otro. |
| **Diseño para PC**: ventana horizontal de 1040×680 (como mucho el 94 % del área de trabajo), cabecera, dos columnas y canales en rejilla con los nombres enteros. Hay un diseño estrecho por debajo de 760 px. | `launcher.html`, `launch.go`, `launch_windows.go` (`launcherSize`), `launch_linux.go`, `launch_darwin.m` | Petición del usuario. |
| **Puente asíncrono en Mac y Linux**: `cpAsk` con una cola `_cpQueue`/`_cpResolve`. | `launch_darwin.go/.m`, `launch_linux.go` | WKWebView y WebKitGTK no devuelven valores de forma síncrona. |
| **Tests de Windows**: tuberías con nombre en vez de sockets Unix (`testipc_*_test.go`). Se saltan los tests que solo valen en Unix. | `instance_test.go`, `mpv_test.go`, `selfupdate_test.go`, `testipc_*` | La suite se colgaba o fallaba en Windows antes de tocar nada. |
| **Arreglo de capas**: el ⚙ quedaba encima del ✕ de Ajustes. | `launcher.html` (`.settings { z-index: 3 }`) | Un botón roto que señaló el usuario. |

### iOS (`ios/`): escrito, **sin compilar nunca**

| Cambio | Archivos |
|---|---|
| **Pestañas**: Listas, Ver (la pantalla de antes) y Ajustes. `RootView` abre en Ver si no hay listas. | `HomeView.swift`, `CanalPeerApp.swift` |
| **Modelo `AppModel` (@MainActor)**: listas, favoritos, grupos, guía y señal; se comunica con el núcleo mediante `MobileLists` y JSON. Mientras algo se reproduce, la pantalla de listas deja de refrescar la guía y la señal. | `Lists.swift` |
| **Pantalla de listas**: menú de listas, ⋯ (importar, nueva, actualizar, info, enlace, guía, reordenar, compartir como M3U, renombrar, borrar), grupos plegables, búsqueda, gestos de deslizar, menú contextual y tirar para actualizar. | `ListsView.swift` |
| **Importar**: enlace, pegar, texto o archivo; muestra una vista previa antes de guardar. También está aquí el resumen de la lista. | `ImportSheet.swift` |
| **Logos**: un `actor LogoStore` con caché en memoria y en disco (7 días, 120 px). | `Logo.swift` |
| **Reproductor**: panel de canales a la derecha, cambio de canal deslizando arriba o abajo, y la guía en la barra de arriba. | `PlayerScreen.swift` |
| **Ajustes**: Exportar (menú de compartir con un `.json`) e Importar (selector de archivos). | `HomeView.swift` (`SettingsTab`) |
| **Textos propios de iOS** (unas 140 claves, EN/ES). `scripts/ios-strings.py` los junta con los de Android; `%s` pasa a `%@` y `%d` a `%lld`, así que en Swift los números se pasan como `Int64`. | `ios/texts/values*/strings.xml`, `scripts/ios-strings.py` |

**Android**: no se ha tocado. Le llegarían las mismas listas mediante `core/lists` y `mobile.Lists`.

---

## 2. Estado

**Terminado y probado en Windows**:
- **Todo el escritorio**: `dist/CanalPeer.exe` 1.9.0 con `updateKey` vacío, así que no se actualiza solo. Las pruebas de escritorio pasan.
- **Las vistas previas**: el lanzador, en el navegador integrado; el panel, en el mpv real con capturas.
- **El scrape**: probado en vivo, unos 150 canales en 10 s.
- **WARP**: probado en vivo.

**A medias**:
- **iOS no se ha compilado nunca.** Una revisión independiente encontró un error de compilación, ya corregido (`await g || s` en `AppModel.watch`). Puede que queden más.
- **Puntos dudosos de iOS**:
  - los `.task { let model = app; … }` dependen de que `.task` herede el actor principal;
  - en `SendSheet.swift`, una variable capturada en callbacks `@Sendable` daría como mucho un aviso.
- **Mac y Linux del escritorio**: `GOOS=linux go vet` y `GOOS=darwin CGO_ENABLED=0 go vet` pasan. El Mac falla solo por `runMain`, que necesita cgo. No se ha ejecutado en ninguno de los dos.
- **Android**: no tiene listas.
- **No se ha añadido ninguna entrada a `core/changelog/changelog.json`.**

**Bugs y limitaciones conocidos**:
- **Logos que el reproductor no muestra**: los SVG (salvo los de Wikimedia) no salen en el panel de mpv. Los logos rotos de una lista no tienen arreglo en el programa.
- **Guía**: solo aparece si la lista trae `url-tvg` o si se pone en ⋯ → Guía…. Los canales se emparejan por tvg-id y, si no, por nombre normalizado.
- **Tests que ya fallaban en Windows antes de los cambios**:
  - en `core/mobile`, `TestEngineProxiesMovie`, `TestMovieSessionServesFile` y `TestPlayedOncePerSession`: Windows bloquea el archivo `ad.url` al borrar el TempDir;
  - `core/warp` `TestAccountRoundTrip`: usa permisos de archivo de Unix.
- **El puerto 6878 puede estar ocupado** si hay instalado otro programa de AceStream: el motor para otras apps lo avisa.
- **`desktop/mpv_test.go`**: algunos tests con mpv falso se saltan en Windows.

---

## 3. Decisiones y cosas descartadas

- **Listas de canales de pago de terceros**: no se abren, no se importan y no se buscan logos ni guías para listas concretas de canales de pago compartidas sin permiso. Solo se hacen funciones genéricas. Con el usuario quedó así: el programa da las herramientas y él pone sus listas.
- **MylinkPaste**: no se analizó su APK ni se integró ese servicio. Cualquier enlace que devuelva la lista como texto plano ya se importa.
- **`golang.org/x/image`**: v0.48.0 se descartó porque subía `x/sys`, `x/text` y `x/sync`; se fijó v0.12.0. Los logos del reproductor se decodifican con png, jpeg, gif y webp.
- **Puerta de enlace IPFS**: `dweb.link` se probó y se descartó (responde 429). Se usa `ipfs.filebase.io`, con `4everland.io` de reserva; `gateway.pinata.cloud` no sirve para ipns.
- **Copia de seguridad**: se descartó la descarga con blob en la página porque no funciona en WKWebView/WebKitGTK; la escribe Go en Descargas. Al importar se junta en vez de reemplazar, para no perder nada.
- **Firma de código en Windows**: no se hizo, porque necesita comprar un certificado; es decisión del dueño.
- **Rebase con upstream o PR al repo original**: el usuario lo descartó ("lo de riesgo para mi copia").
- **Señal**: se usa el scrape en vez de conectarse a los peers, porque es barato, no se anuncia y no descarga nada.
- **Lógica compartida**: se movió a `core/lists` en vez de reescribirla en Swift.

---

## 4. Compilar y probar en Windows

**Herramientas (este PC)**:
- **Go 1.27.5**, instalado sin permisos de administrador en `%LOCALAPPDATA%\Programs\go`. No está en el PATH.
- **Git 2.51** (Git Bash), Python 3.13, Node 24 (solo para `node --check` del JS del lanzador).
- Lo que no hay: GitHub CLI (`gh`), make, Java, el SDK de Android ni Xcode.
- **Git**: `core.autocrlf=true` y `core.longpaths=true`; sin `longpaths`, el clon falla con "Filename too long".
- **mpv**: el `desktop/mpvbin/` (ignorado por git) se rellenó con el mpv oficial v0.41.0: `mpv.exe.gz`, `vulkan-1.dll.gz`, `SHA256SUMS` y `VERSION`. Lo genera `scripts/package-desktop.sh`.
- **Icono y manifiesto**: `desktop/rsrc_windows_amd64.syso` se generó con `go-winres` (`scripts/package-desktop.sh`) y no se sube al repo.

**Comandos** (Git Bash). Los primeros van desde `desktop/`; `GOTOOLCHAIN=local` evita que Go intente descargar otra versión:

```sh
export PATH="$LOCALAPPDATA/Programs/go/bin:$PATH" GOTOOLCHAIN=local

GOPROXY=off go vet . && GOPROXY=off go test .
GOOS=linux CGO_ENABLED=0 GOPROXY=off go vet .
GOFLAGS=-mod=readonly GOPROXY=off GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -trimpath -ldflags="-s -w -H windowsgui -X main.version=1.9.0 -X main.updateKey=" -o ../dist/CanalPeer.exe .
grep -c -a -i "<usuario de Windows>\|<nombre>\|scratch-workspaces\|outlook" ../dist/CanalPeer.exe   # tiene que dar 0

cd ../core && GOPROXY=off go vet ./lists ./mobile ./ace && GOPROXY=off go test ./lists ./ace ./stats
```

- **No uses `-mod=mod`**: reescribe `core/go.mod`.
- **Comprobar el JS del lanzador**: saca el último `<script>` de `launcher.html`, cambia `{{…}}` por `0` y pásalo por `node --check`.
- **Mientras el programa está abierto**, compilar deja un `CanalPeer.exe~`: bórralo y vuelve a abrir el programa.
- **Variables de entorno usadas**: solo `PATH`, `GOTOOLCHAIN`, `GOPROXY`, `GOFLAGS`, `GOOS`, `GOARCH` y `CGO_ENABLED`.
- **Datos del programa en Windows**: `%APPDATA%\canalpeer\`, con `lists.json`, `settings.json`, `history.json`, `epg/`, `logos/`, `descriptors/` y `canalpeer.log`.

**Trucos de esta sesión**:
- **Ediciones de texto**: cuidado al editar con python/heredoc desde Bash. `\n`, `\\` y `﻿` se convierten en caracteres reales. Usa la herramienta Edit, o `chr(92)` y `string(rune(…))`.
- **Comprobar el iPhone sin Mac**:
  - `python scripts/ios-strings.py` genera los textos;
  - un script aparte comprobó que cada `t("…")` existe y que los formatos coinciden.
- **Vista previa del lanzador**: se renderizó el HTML con un test temporal (`zz_dump_test.go`) a un archivo y se abrió en el navegador integrado. Ese archivo de test no está en el repo.

---

## 5. Releases y claves

- **Release desde Windows: nunca se ha hecho.** El `.exe` de esta sesión es local, con `-X main.updateKey=` vacío, y no se ha subido a ningún sitio. Las releases se hacen con `make release` en el Mac del mantenedor (ver `AGENTS.md`); no publicar nada sin una orden explícita.
- **Claves**: siempre fuera del repo, y en este PC no hay ninguna. Solo se sabe por los scripts dónde se esperan:
  - **Android**: el keystore en la ruta de `CANALPEER_KEYSTORE`, con la contraseña en `CANALPEER_KEYSTORE_PASSWORD` (`android/app/build.gradle.kts`). `scripts/publish-android.sh` las carga de `$CANALPEER_SECRETS/release.env`.
  - **Actualizaciones** (ed25519): `CANALPEER_UPDATE_KEY`, cargada de `$CANALPEER_SECRETS/update-key.env`. La genera `core/cmd/sign gen`.
  - **Bucket R2**: el archivo al que apunta `CANALPEER_R2_ENV`, más `CANALPEER_R2_ENDPOINT`.
  - **Privacidad en iOS**: `CANALPEER_PRIVATE` son las palabras que `scripts/package-ios.sh` busca en la `.ipa` para que no se cuele nada personal.
  - **Caché de compilación**: `CANALPEER_CACHE` (por defecto `~/.cache/canalpeer`).

---

## 6. Memoria y preferencias del usuario

La memoria persistente de Claude para este proyecto en Windows **está vacía**; no se guardó nada. Lo que sigue son las preferencias y reglas que el usuario dejó claras durante la sesión:

- **Idioma**: siempre en español. En una ocasión respondí en inglés y lo corrigió. El código, los comentarios y los commits van en inglés (`AGENTS.md`).
- **Trabajo**: pide resultados compilados y listos para usar ("no hace falta que hagas tantas pruebas, solo añade la función y compílalo"). Le gusta ver el progreso y probar él mismo el programa.
- **Commits**: no hacer commit ni push sin que lo pida; no publicar ni desplegar nunca sin una orden explícita.
- **Privacidad**: nada personal (nombre, correo, rutas de casa) en binarios, commits ni servicios externos. Tras cada compilación se hace un grep de privacidad, que tiene que dar 0.
- **Archivos**: no citarle rutas internas de la app; enlazar los archivos con rutas relativas.
- **Listas**: no abrir, importar ni buscar logos o guías para sus listas concretas de canales de pago. Solo funciones genéricas.
- **Después de compilar**: decirle que cierre y vuelva a abrir CanalPeer.
- **Equipos**: tiene un Mac para iOS y usa también un Fire TV (preguntó por la versión para Fire TV, que queda pendiente).

---

## 7. Cambios después de preparar `canalpeer-para-mac.zip`

**Ninguno en el código.** Se comparó el zip con el árbol de trabajo y todo es idéntico, salvo `desktop/mpvbin/README`, que el zip no incluía a propósito. El arreglo de `await g || s` se hizo **antes** de crear el zip.

Lo único nuevo después es este documento y la rama `windows-handoff`.
