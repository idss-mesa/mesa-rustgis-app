### MESA RustGIS (GPU)

#### Description and Quick Start

[RustGIS](https://github.com/opengeos/RustGIS) is a GIS for viewing, editing and analysing maps. This app runs the **RustGIS 0.10.0 desktop program** in an Ubuntu desktop in your browser, and draws on an NVIDIA GPU. **MESA RustGIS** (the CPU version) is different: it runs RustGIS as a web page and draws with your own computer.

1. Launch the app with **Mount data store in analysis** left on (the default), and open the analysis when it is ready. RustGIS opens with the desktop. To start it again, use the desktop icon or **Applications › Science › RustGIS**.
2. In RustGIS, choose **Open** or **Add Data**. The sidebar of the file window has **My Data Store** (`/data-store/iplant/home/<your username>`) and **Community Data** (`/data-store/iplant/home/shared`).
3. Save projects and exports under **My Data Store** to keep them. Files left elsewhere on the desktop are gone when the analysis ends.

Good to know:

- Choose the CPU version unless you need this one. GPUs are a limited, shared resource: a launch can wait in the queue until a GPU is free. End the analysis when you are done.
- RustGIS uses one GPU. Choosing more than one does not make it faster.
- The status bar shows **GPU** when RustGIS's GPU map renderer is on. Click it to switch to CPU drawing if a map looks wrong; the renderer is a beta feature of RustGIS.
- The desktop also has the tools of **MESA KASM Ubuntu Desktop (GPU)**, including AI coding agents and Data Store tools. Run `mesa-gpu-check` in a terminal to check the GPU.
- Anyone you share the analysis with can read and write the same Data Store folders as you. Share it only with people you would give that access.

#### Test Data

RustGIS opens with a sample map, World Atlas. Public data sets are under **Community Data**.

#### Input File(s)

None are required.

#### Parameters Used in App

None.

#### Output File(s)

Files saved under **My Data Store** are in your Data Store immediately.

### License

The app is Apache-2.0: image `harbor.cyverse.org/vice/mesa-rustgis` (tags ending in `-gpu`), source <https://github.com/idss-mesa/mesa-rustgis-app>. RustGIS is Apache-2.0, copyright its authors; its third-party licences are in `/opt/rustgis/THIRD-PARTY-LICENSES.txt`.

### Reference(s)

- RustGIS: <https://github.com/opengeos/RustGIS>
- CyVerse VICE: <https://learning.cyverse.org/vice/>
