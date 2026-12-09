# License

Shane OHara's own work in this repository (the relay and the museum, the web client's wrapper, the
scripts, the server configuration and the documents) and the browser client it grew from are under
the MIT License below. Some parts are other people's and keep their own licenses; they are listed
under "Other licenses".

## MIT License

Copyright (c) 2025 yohimik
Copyright (c) 2025-2026 Shane OHara

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

## Other licenses

These parts are not covered by the MIT License above. Each keeps its own license.

- **Xash3D FWGS**, the engine, under the GNU GPL, version 3 or later
  (https://github.com/FWGS/xash3d-fwgs). This covers `engine/xash3d-fwgs` (its build files), the
  engine changes in `engine/patches` (under the same license), `web/vendor/xash3d-fwgs-1.2.2.tgz`
  and the engine's WebAssembly builds under `archive/2025/client/assets`.
- **CS16Client**, the game's client code, under the GNU GPL, version 2 or later
  (https://github.com/Velaron/cs16-client). This covers `engine/cs16-client`, the client changes
  in `engine/patches` (under the same license) and `web/vendor/cs16-client-0.1.2.tgz`.
- **ReHLDS** (https://github.com/dreamstalker/rehlds) and **AMX Mod X**
  (https://github.com/alliedmodders/amxmodx), the game server and its plugin system, under the GNU
  GPL. They are not in this repository; `cs-server` holds only their configuration, which is
  Shane's.
- **Community plugins** in `cs-server/plugins` keep their authors' terms, which each file's header
  names (GPL for those that say). `museum.sma` is Shane's.
- **yohimik's WebAssembly Counter-Strike 1.6 client**, MIT (notice above). Its repository,
  `yohimik/webxash3d-fwgs`, was withdrawn by its author in 2026. Changes made here: memory
  management fixes, dynamic host detection, protocol bridging.

## Valve's game and the community's maps

This is an unofficial fan site and archive, not affiliated with Valve. Counter-Strike and Half-Life
are Valve's. No game files are in this repository. `web/public/background.jpg` and its copy under
`archive/2025` are Valve's Counter-Strike artwork. The maps and models shown in the museum belong to
whoever made them, credited where the files say who.

## Thanks

This project plays Counter-Strike 1.6 in a browser by bridging WebRTC data channels to the game's
UDP traffic, so web players join real ReHLDS servers alongside Steam players. Thanks to yohimik for
pioneering the WebAssembly build of the Half-Life engine, and to everyone who keeps the old game's
servers, tools and maps alive.
