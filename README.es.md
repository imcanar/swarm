<p align="center">
  <img src="brand/banner.png" alt="Swarm: canales AceStream en directo, de igual a igual, en iPhone, Fire TV, Android, Windows, Mac y Linux" width="100%">
</p>

<p align="center">
  <a href="https://github.com/imcanar/swarm/releases/latest"><img alt="Descargar" src="https://img.shields.io/badge/descargar-última-F2B33D?style=flat-square&labelColor=17191F"></a>
  <img alt="Plataformas" src="https://img.shields.io/badge/iPhone%20·%20Fire%20TV%20·%20Android%20·%20Windows%20·%20Mac%20·%20Linux-17191F?style=flat-square">
  <a href="LICENSE"><img alt="Licencia: GPL-3.0" src="https://img.shields.io/badge/licencia-GPL--3.0-F2B33D?style=flat-square&labelColor=17191F"></a>
</p>

<p align="center">
  <a href="README.md">English</a> · <b>Español</b>
</p>

**Swarm** reproduce canales AceStream en directo en tus propios dispositivos.
Cada uno se une al enjambre por sí mismo, recibe la emisión de otros
espectadores y la reparte, sin servidor en medio y sin instalar el motor de
AceStream.

## Funciones

- **Pegar y ver.** Basta con un content id o un enlace `acestream://`. Los
  enlaces se abren directamente en el reproductor.
- **Listas de canales.** Importa listas M3U desde un enlace, un archivo o un
  texto pegado. Swarm muestra sus grupos, logos y lo que se emite ahora (guía
  XMLTV), con un punto verde o rojo según haya alguien compartiendo cada canal
  en ese momento. Puedes buscar en ellas y marcar canales en Favoritos.
- **Panel de canales en el reproductor.** Cambia de canal sin salir del vídeo:
  deslizando en el iPhone, o con RePág / AvPág y el panel de la tecla `c` en el
  ordenador.
- **Imagen dentro de imagen en el iPhone.** Sal de la app y el canal sigue en
  una ventana flotante.
- **Pensado para la tele.** Primero Fire TV y Android TV, cómodo con el mando.
  Envía un canal del móvil a la tele, o a cualquier tele DLNA.
- **Copias de seguridad.** Todas las listas en un archivo, para pasarlas a otro
  dispositivo.
- **Tú decides cuánto compartes.** Subida normal, limitada o ninguna. VPN
  opcional (Cloudflare WARP) para redes que bloquean el P2P.
- **En español e inglés.** La app de Android también habla francés, alemán,
  italiano y portugués.

## Capturas

<p align="center">
  <img src="docs/screenshots/iphone-watch.png" alt="Ver: pega un content id o un enlace" width="30%">
  &nbsp;
  <img src="docs/screenshots/iphone-channels.png" alt="Canales: importa una lista M3U" width="30%">
  &nbsp;
  <img src="docs/screenshots/iphone-settings.png" alt="Ajustes: VPN y copia de las listas" width="30%">
</p>

## Descargas

Todas las plataformas salen a la vez y con la misma versión, en la página de
[Releases](https://github.com/imcanar/swarm/releases/latest).

| Plataforma | Archivo | Cómo instalarlo |
|---|---|---|
| **Fire TV / Android TV** | `Swarm-<versión>-android.apk` | Instálalo aparte, por ejemplo con la app Downloader o con `adb install`. |
| **Móvil Android** | `Swarm-<versión>-android.apk` | Abre el APK y permite instalar desde esa fuente. |
| **iPhone / iPad** | `Swarm-<versión>-ios.ipa` | Sin firmar: fírmalo e instálalo con Sideloadly, AltStore o SideStore. |
| **Windows** | `Swarm-<versión>-windows-x64.exe` | Ábrelo. Lleva su propio reproductor. |
| **Mac** (Apple silicon) | `Swarm-<versión>-mac.zip` | Descomprímelo y mueve `Swarm.app` a Aplicaciones. |
| **Linux** (x64, arm64) | `Swarm-<versión>-linux-<arq>.tar.gz` | Descomprímelo y ejecuta `swarm`. Reproduce con el `mpv` de tu distribución. |

Las apps buscan versiones nuevas en este repositorio. La app de escritorio se
actualizará sola cuando las releases vayan firmadas; hasta entonces, avisa de
que hay una nueva.

## Cómo funciona

```
 tu dispositivo ──┐
                  ├──  enjambre AceStream  ──  otros espectadores
     tracker ─────┘          (P2P)
```

Un núcleo en Go, compartido por todas las apps, habla el protocolo de
AceStream: encuentra peers a través de los trackers del canal, comprueba cada
trozo contra la firma del canal cuando la tiene y sirve la emisión en el propio
dispositivo como un stream MPEG-TS local. Cada app reproduce ese stream:
ExoPlayer en Android, VLCKit en el iPhone y mpv en el ordenador.

Los trackers y los demás espectadores ven tu dirección IP, como en cualquier
app P2P. Qué envía cada app, y a dónde, está en
[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#what-the-apps-send) (en inglés).

## Compilar

```sh
make test            # núcleo en Go
make desktop-test    # app de escritorio
make android-apk     # Android de depuración (necesita el SDK y el NDK de Android y JDK 21)
```

La estructura, cómo se compila cada plataforma y cómo se hacen las releases
están en [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md). El símbolo y los colores,
en [brand/](brand/README.md).

## Créditos

Swarm parte de [CanalPeer](https://github.com/pineda89/canalpeer) 1.9.0 y, como
él, es software libre bajo la
[Licencia Pública General de GNU, versión 3](LICENSE). Reproduce vídeo con
[mpv](https://mpv.io) (GPL), [VLCKit](https://code.videolan.org/videolan/VLCKit)
(LGPL) y [ExoPlayer / Media3](https://github.com/androidx/media), y usa la
tipografía [Outfit](https://fonts.google.com/specimen/Outfit) (SIL Open Font
License).

Swarm no tiene relación con AceStream. No incluye canales propios: tú pones las
listas y los enlaces que quieres ver.
