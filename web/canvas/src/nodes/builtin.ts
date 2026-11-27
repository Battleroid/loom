// Registers every node type the bundle ships. New types (M4 media, M5 links) add one import here.
import "./placeholder.tsx";
import "./note.tsx";
import "./image.tsx";
import "./video.tsx";
import "./audio.tsx";
import "./file.tsx";
import "../media/ingest.ts"; // files dropped or pasted on the board (ingest order 10)
import "./link.tsx";
