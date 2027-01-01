# Package of emotes

In *Administration*, *Reactions*, the admin can download all emotes as one zip and import such a zip on another instance. A package can also
be made by hand:

```
emotes.zip
├── emotes.json
└── images/
    ├── duck.png
    └── dance.gif
```

```json
{
  "format": "kachana-emotes",
  "version": 1,
  "emotes": [
    { "name": "duck", "file": "images/duck.png", "position": 0, "retired": false },
    { "name": "dance", "file": "images/dance.gif", "position": 1 }
  ]
}
```

- `name` has 2 to 24 lowercase letters without accents, digits and underscores, at least one of them a letter. People write it as `:duck:`.
- `file` is a path inside the package, to a PNG, WebP or GIF.
- `position` orders the emotes, from 0 to 1000; without it, the order in the file counts. `retired` can be left out.
- Everything can be in one folder, as when a whole folder is packed. Files such as `__MACOSX` and `.DS_Store` are ignored.

Limits: 32 MB for the zip, 48 MB unpacked, 300 emotes, 2 MB for an image, 512 × 512 pixels for an animation.

Before anything is saved, the page shows what is new, what is the same and what clashes with an emote of the same name. For each clash the
admin keeps the current emote, replaces it, or adds the other one under a new name. Replacing takes the image, position and retirement from the
package; reactions people already used stay. Nothing is deleted, and a package with a mistake is not imported at all.
