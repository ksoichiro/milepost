# Export and import in pieces

Changes 4.11 of the [main design](2026-10-24-fuda-design.md) and 4.5 of the
[polish design](2026-10-25-fuda-polish-design.md): how the snapshot moves, not
what is in it.

## 1. Goal

`milepost data export` and `milepost data import` held the whole snapshot in
memory, several copies of it, in the server and again in the command. On a 1 GB
VPS the kernel stopped the server. Both must work there, with the command on the
same machine.

Memory may grow with the number of tasks and with the size of the largest task.
It must not grow with the total size of the texts and images.

Not part of this: a new snapshot version, partial exports, and progress output.

## 2. How the owner uses it

**When.** To keep a copy outside the database, to read the tasks as Markdown, or
to move the data into a new, empty server.

**Where.** On the command line, as before. There is no screen for it.

| Step | Command | What it does |
| --- | --- | --- |
| Export | `milepost data export --out milepost.json` | Writes the file when the whole snapshot has arrived. If the transfer breaks, the command fails and an older `milepost.json` stays as it was |
| Markdown | `milepost data export --format markdown --out DIR` | Writes the same files as before |
| Import | `milepost data import milepost.json` | Checks the whole file, then writes everything or nothing. The database must be empty |

The commands, flags and messages do not change. The JSON file stays indented, only
the order of its keys changes. Older files can still be imported.

Both need free disk space for the time they run: the server in its data
directory, about the size of the JSON file, and the Markdown export as much again
in the output directory. `-` as the input of an import is copied to the temporary
directory first when it is a pipe. On a machine that keeps `/tmp` in memory, pass
a file name instead.

**When done.** Nothing. The temporary copies are gone when the command ends, also
after a crash. One can stay: if the command is killed during a JSON export, a file
named `.milepost-export-*` is left next to the output file. Delete it.

## 3. Decisions

### 3.1 The format stays, the order changes

The snapshot stays one JSON document of version 3, so old servers and commands
can read new files and the other way round. Two things make it readable in
pieces:

- `projects` is the last key of the document, and `tasks` is the last key of each
  project. Everything else is small and is kept in memory.
- A reader takes the keys in any order, since older files have `tasks` in the
  middle. It hands out one task at a time.

`internal/snapshot` has the reader and the writer. The server and the command use
the same ones.

JSON Lines or an API with pages were the alternatives. Both would need a second
format next to the one that old files have. Pages would also lose the single
read transaction that makes an export consistent.

### 3.2 The server goes through a temporary file

| | Without a file | With a file (chosen) |
| --- | --- | --- |
| Export, slow or stalled client | keeps the read transaction open, and the WAL grows | the transaction ends when the file is written |
| Export, error in the middle | the client gets half a document with status 200 | a normal error response |
| Import, check before writing | not possible without the whole document in memory | the file is read more than once |

The file is in the data directory and not in `/tmp`, which some Linux
distributions keep in memory. It is removed from the directory as soon as it is open, so nothing is
left after a crash.

### 3.3 The checks of an import stay

1. The request is copied to the file (at most 2 GiB, as before).
2. The document is read once. Each task is checked against the API schema, and the
   image data against the image IDs.
3. The store reads it again and checks the references between the rows. Of the
   tasks it keeps the IDs, not the texts.
4. The store reads it a last time and inserts task by task in one transaction. The
   database is empty, so the search index gets each task without the search for an
   older row that every other write does.
5. The image files are written.

An error in 1 to 3 writes nothing. An error in 4 rolls back.

### 3.4 The command

It reads the file it imports with the same reader and sends it on through the
writer, one task at a time. This fills in keys that an old file does not have and
drops keys this version does not know, which the old command did by decoding the
file.

The Markdown export needs links between tasks of any project. It reads the
snapshot twice: first to keep the titles, states and relations without the texts,
then to write the files.
