<p align="center">
  <a href="README.md"><img alt="English" src="https://img.shields.io/badge/Language-English-17191F?style=for-the-badge&labelColor=17191F"></a>
  <a href="README.es.md"><img alt="Español" src="https://img.shields.io/badge/Idioma-Español-F2B33D?style=for-the-badge&labelColor=17191F"></a>
</p>

<p align="center">
  <img src="brand/banner.png" alt="Swarm: canales AceStream en directo, de igual a igual, en iPhone, Fire TV, Android, Windows, Mac y Linux" width="100%">
</p>

<p align="center"><b>Canales en directo, directamente del enjambre. Sin servidor, sin motor, sin cuenta.</b></p>

<p align="center">
  <a href="https://github.com/imcanar/swarm/releases/latest"><img alt="Descargar" src="https://img.shields.io/badge/⬇%20descargar-última%20versión-F2B33D?style=flat-square&labelColor=17191F"></a>
  <a href="#-descargas"><img alt="Fire TV: código de Downloader 9900840" src="https://img.shields.io/badge/📺%20Fire%20TV-código%20Downloader%209900840-F2B33D?style=flat-square&labelColor=17191F"></a>
  <img alt="Plataformas" src="https://img.shields.io/badge/plataformas-iPhone%20·%20Fire%20TV%20·%20Android%20·%20Windows%20·%20Mac%20·%20Linux-F2B33D?style=flat-square&labelColor=17191F">
  <img alt="De igual a igual" src="https://img.shields.io/badge/P2P-sin%20servidor-A3A9B3?style=flat-square&labelColor=17191F">
  <img alt="Sin cuenta" src="https://img.shields.io/badge/cuenta-ninguna-A3A9B3?style=flat-square&labelColor=17191F">
  <a href="LICENSE"><img alt="Licencia: GPL-3.0" src="https://img.shields.io/badge/licencia-GPL--3.0-A3A9B3?style=flat-square&labelColor=17191F"></a>
  <img alt="Hecho con Go" src="https://img.shields.io/badge/núcleo-Go-A3A9B3?style=flat-square&labelColor=17191F&logo=go&logoColor=F2B33D">
</p>

<p align="center">
  <a href="#-descargas">⬇&nbsp;Descargas</a> ·
  <a href="#-funciones">✨&nbsp;Funciones</a> ·
  <a href="#-cómo-funciona">🐝&nbsp;Cómo funciona</a> ·
  <a href="#-privacidad">🔒&nbsp;Privacidad</a> ·
  <a href="#-compilar">🛠&nbsp;Compilar</a> ·
  <a href="docs/DEVELOPMENT.md">📖&nbsp;Documentación</a>
</p>

<p align="center">
  <a href="https://github.com/imcanar/swarm/releases/latest"><img src="docs/screenshots/hero.png" alt="Swarm en el iPhone: Canales, Ver y Ajustes" width="860"></a>
</p>
<p align="center"><sub>Swarm en el iPhone: tus listas de canales, pegar y ver, y los ajustes. La misma app funciona en Fire TV, Android, Windows, Mac y Linux.</sub></p>

---

**Swarm** reproduce canales AceStream en directo en tus propios dispositivos.
Cada uno se une al enjambre por sí mismo, recibe la emisión de otros
espectadores y la reparte: sin servidor en medio y sin instalar el motor de
AceStream.

## ⬇ Descargas

<table align="center"><tr><td align="center">
<h3>📺 Fire TV · Android TV</h3>
En la app <b>Downloader</b>, escribe el código<br>
<h1><code>9900840</code></h1>
y pulsa <b>Install</b>. Siempre descarga la última versión.<br>
<sub>O abre <a href="https://aftv.news/9900840">aftv.news/9900840</a> en cualquier navegador.</sub>
</td></tr></table>

Todas las plataformas salen a la vez y con la misma versión, en la página de
[**Releases**](https://github.com/imcanar/swarm/releases/latest).

| | Plataforma | Archivo | Cómo instalarlo |
|:-:|---|---|---|
| 📺 | **Fire TV · Android TV** | `Swarm-android.apk` | En la app Downloader, escribe **9900840**. O con `adb install`. |
| 🤖 | **Móvil Android** | `Swarm-android.apk` | Abre el APK y permite instalar desde esa fuente. |
| 📱 | **iPhone · iPad** | `Swarm-<versión>-ios.ipa` | Fírmalo e instálalo con Sideloadly, AltStore o SideStore. |
| 🪟 | **Windows** | `Swarm-<versión>-windows-x64.exe` | Ábrelo. Lleva su propio reproductor. |
| 🍎 | **Mac** (Apple silicon) | `Swarm-<versión>-mac.zip` | Descomprímelo y mueve `Swarm.app` a Aplicaciones. |
| 🐧 | **Linux** (x64 · arm64) | `Swarm-<versión>-linux-<arq>.tar.gz` | Descomprímelo y ejecuta `swarm`. Reproduce con el `mpv` de tu distribución. |

> [!NOTE]
> La app del iPhone no está en la App Store. El `.ipa` va sin firmar: una
> herramienta de sideload lo firma con tu propio Apple ID. Con un Apple ID
> gratuito hay que volver a firmarlo cada 7 días.

> [!TIP]
> **¿Vienes de CanalPeer?** Swarm se instala a su lado y guarda sus propios
> datos. Para traer tus listas, expórtalas en los ajustes de CanalPeer e importa
> el archivo en los de Swarm.

## ✨ Funciones

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>▶️ Pegar y ver</h3>
      Basta con un content id o un enlace <code>acestream://</code>. Los enlaces se abren directamente en el reproductor.
    </td>
    <td width="50%" valign="top">
      <h3>📋 Listas de canales</h3>
      Importa listas M3U desde un enlace, un archivo o un texto pegado. Grupos, logos, favoritos y búsqueda, con un punto verde o rojo según haya alguien compartiendo cada canal ahora mismo.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>🗓 Qué echan ahora</h3>
      Añade una guía XMLTV y cada canal muestra el programa en emisión, con su progreso.
    </td>
    <td valign="top">
      <h3>🔀 Cambia sin salir</h3>
      Un panel de canales dentro del reproductor: deslizando en el iPhone, o con RePág / AvPág y el panel de la tecla <code>c</code> en el ordenador.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>🖼 Imagen dentro de imagen</h3>
      En el iPhone, sal de la app y el canal sigue en una ventana flotante.
    </td>
    <td valign="top">
      <h3>📺 Pensado para la tele</h3>
      Primero Fire TV y Android TV, cómodo con el mando. Envía un canal del móvil a la tele, o a cualquier tele DLNA.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>🎚 Tú decides qué compartes</h3>
      Subida normal, limitada o ninguna. VPN opcional (Cloudflare WARP) para redes que bloquean el P2P.
    </td>
    <td valign="top">
      <h3>💾 Copias e idiomas</h3>
      Todas las listas en un archivo, para pasarlas a otro dispositivo. En español e inglés en todas partes; además en francés, alemán, italiano y portugués en Android.
    </td>
  </tr>
</table>

## 🐝 Cómo funciona

```mermaid
flowchart LR
    L["📋 Tu lista o enlace"] --> C
    subgraph D["Tu dispositivo"]
        C["Núcleo de Swarm (Go)<br/>encuentra peers, comprueba trozos"] -->|"stream MPEG-TS local"| P["Reproductor<br/>ExoPlayer · VLCKit · mpv"]
    end
    T["Trackers"] -. "quién tiene el canal" .-> C
    C <-->|"trozos de la emisión"| S(("🐝 Otros espectadores"))
```

Un núcleo en Go, compartido por todas las apps, habla el protocolo de
AceStream. Encuentra peers a través de los trackers del canal, comprueba cada
trozo contra la firma del canal cuando la tiene y sirve la emisión en el propio
dispositivo. Cada app la reproduce con el reproductor de su plataforma.

## 🔒 Privacidad

- **Sin cuenta**, y tus listas se quedan en tu dispositivo: solo se descargan
  de los enlaces que tú das.
- **P2P significa que tu IP es visible** para los trackers y los demás
  espectadores, como en cualquier app P2P. La opción de VPN la oculta tras
  Cloudflare WARP.
- **Estadísticas anónimas**, que puedes desactivar en la app de escritorio: un
  identificador de instalación aleatorio al abrir la app, y qué canal empieza a
  reproducirse.

Todo lo que envía cada app, y a dónde, está en
[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#what-the-apps-send) (en inglés).

## 🛠 Compilar

```sh
make test            # núcleo en Go
make desktop-test    # app de escritorio
make android-apk     # Android de depuración (necesita el SDK y el NDK de Android y JDK 21)
make ios-project     # iPhone: el proyecto de Xcode (necesita Xcode, gomobile y XcodeGen)
```

Cómo está organizado el código, cómo se compila cada plataforma y cómo se hacen
las releases: [**docs/DEVELOPMENT.md**](docs/DEVELOPMENT.md) (en inglés). El
símbolo, los colores y la tipografía: [**brand/**](brand/README.md).

## ❤️ Créditos

Swarm parte de [CanalPeer](https://github.com/pineda89/canalpeer) 1.9.0 y, como
él, es software libre bajo la
[Licencia Pública General de GNU, versión 3](LICENSE). Reproduce vídeo con
[mpv](https://mpv.io) (GPL), [VLCKit](https://code.videolan.org/videolan/VLCKit)
(LGPL) y [Media3 ExoPlayer](https://github.com/androidx/media), y usa la
tipografía [Outfit](https://fonts.google.com/specimen/Outfit) (SIL Open Font
License).

> [!IMPORTANT]
> Swarm no tiene relación con AceStream. No incluye canales: tú pones las listas
> y los enlaces que quieres ver.
