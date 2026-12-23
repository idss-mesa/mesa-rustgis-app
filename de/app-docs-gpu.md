### MESA RustGIS (GPU)

#### Description and Quick Start

[RustGIS](https://github.com/opengeos/RustGIS) is a GIS for viewing, editing and analysing maps. This app is **MESA RustGIS** with a built-in **AI Assistant**: tell it what to do in plain language, and it works on your map. The AI model runs on an NVIDIA GPU inside your analysis. You need no account or key.

1. Launch the app with **Mount data store in analysis** left on (the default), and open the analysis when it is ready.
2. Choose **Open** or **Add Data**, or the **Data Store** tab at the right edge, to open files from your Data Store or **Community Data**.
3. Press **Ctrl+K**, type **assistant** and press Enter to open the AI Assistant. Try "Hide the Rivers layer" or "Colour the countries by continent". It can also look in your Data Store: "Find the GeoTIFFs in my home folder and add one to the map".

Good to know:

- The model needs a minute or two after launch. The map works meanwhile, and a question asked early is answered when the model is ready.
- Check the assistant's work. It is a small model and can make mistakes. It asks before reading or writing files or using the internet, and **Undo** takes back changes to the map.
- Your questions and data stay in the analysis unless you choose another provider in the assistant's settings. One exception: when the assistant looks up a scientific term, it sends words from your own message to the public EBI Ontology Lookup Service. The reply shows each lookup.
- The assistant can read metadata of public data with MESA's tools. It cannot see the metadata of private data.
- Maps are drawn by your own computer, as in the CPU version. Choose the CPU version if you don't need the assistant: GPUs are a limited, shared resource, and a launch can wait until one is free. End the analysis when you are done.
- The assistant uses one GPU. Choosing more does not make it faster.
- Anyone you share the analysis with can read and write the same Data Store folders as you. Share it only with people you would give that access.

#### Test Data

RustGIS opens with a sample map, World Atlas. Public data sets are under **Community Data**.

#### Input File(s)

None are required.

#### Parameters Used in App

None.

#### Output File(s)

Files saved to your Data Store folders are there immediately.

### License

The app is Apache-2.0: image `harbor.cyverse.org/vice/mesa-rustgis` (tags ending in `-gpu`), source <https://github.com/idss-mesa/mesa-rustgis-app>. RustGIS and the AI model, Gemma 4 12B, are Apache-2.0; Ollama and mesa-mcp are MIT.

### Reference(s)

- RustGIS: <https://github.com/opengeos/RustGIS>
- Ollama: <https://ollama.com>
- CyVerse VICE: <https://learning.cyverse.org/vice/>
