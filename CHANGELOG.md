# Changelog

## [0.3.0] - 2026-12-19

- Adopt latest documentation and validation templates from the Python project.
- Add the `regex` module to Starlark expressions.
- Use strftime directives for parsing datetimes as well as formatting.
- Refuse datetime formats with wrong or missing strftime directives.
- Use UTC for datetimes without timezone indication.
- Read the first record and seed every variable before the record loop starts.
- Count a group run with no title on the page where its first band is.
- Count a group run whose title moves to the next page on that page.
- Leave out the pages that end with nothing drawn on them.
- While none of a new record is placed, build footers against previous record.
- Refuse a NUL character in the paths that a template names.
- When an inline subreport's template has a band it may not have,
  name the band and its file in the error.
- Leave empty group tables out of the CBOR header, as in NDJSON.
- Refuse a font file with missing or damaged tables.
  Before, its text was measured with wrong widths.
- When a font on the machine is damaged, use the next font that matches.
- Add `WithModule`: give the expressions of a template functions
  and constants of the program.
- Read a string that `WithParam` gives as text, by the type and the format
  of the parameter. Read other Go values as the values of a record.
  A time that is given to a `date` parameter is now the start of its day.
- Refuse `nil`, durations, and bytes as parameter values. In an `object`
  or a `list` parameter, refuse a value that an expression cannot hold,
  such as a function. Before, it became `None`.
- Accept every integer and float type, pointers, slices, and structs in
  declared record members. Before, an `int32` or a `[]string` was refused.
- Refuse a value that contains itself, or that is more than 100 records
  or lists deep. Before, a value that contains itself stopped the program.
- Keep a `time.Duration` and a `[]byte` as a duration
  and bytes in a field that the template does not declare.
  Before, they became an integer and a list of integers.
- Read a `float32` by its own digits.
  Before, 19.99 became 19.989999771118164.
- Read a `*big.Int` as an integer. Before, it became an empty record.
- Keep the zeros at the end of a decimal in a `string` member.
  Before, 5.00 became "5".
- Refuse a record of a subreport that has a key that is not a string.
- Use the bytes that a `data` expression gives as they are.
- When the `data` expression of a font fails, give the cause in the error.
  Before, the error said that the `data` node did not exist.
- In a glyph warning, use the name that the font has in the printout.
  Before, a warning from a subreport could name a font of its host.
- Add `printout.Join`: make one document from several printouts.
- Add `RegisterTypeface`: set a typeface from the files that the program names.
- Read the fonts of the machine once, and again only when a font file changes.
  Before, each build read them all.
- Keep the last font faces that were used open between builds.
- Report the diagnostics about the fonts of the machine once for each build.
  Before, each subreport template that used these fonts repeated them.
- Find the font files of a printout that is read from CBOR.
  Before, a relative path was not read from the directory of the printout.
- When a printout is read, keep the absolute paths of all platforms.
  Before, Windows read `/usr/share` as a relative path.
- Count the characters of a string, not its bytes, in `len`, an index,
  a slice, and the positions that methods such as `find` take and give.
  Before, `title[:20]` could cut a character in two.
- Remove the `elems` and `elem_ords` methods of strings.
  Use `codepoints` and `codepoint_ords`. Bytes keep `elems`.
- Compare a decimal with an integer by value, so that `amount > 0` works.
  Before, it was an error, and `amount == 0` was always false.
  A decimal and an equal integer are now one key of a dict
  and one member of a set.
- Keep a member that the argument of `symmetric_difference` gives twice.
  Before, `set([1]).symmetric_difference([2, 2])` left the 2 out.
- Refuse a value that a set cannot have, such as a list,
  in the `symmetric_difference` of an empty set too.
  Before, the first such value was left out with no error.
- Add the `round` function, which gives an integer.
  A parameter, a variable, or a group can no longer have this name.
  Read a record field that has it as `THIS.round`.
- Let `abs` take a decimal.
- Write all the digits of a decimal with `%e` and `%g`, and round halves
  away from zero. Before, these formats changed it to a float.
- Skip `None` in the `sum`, `avg`, `min`, `max`, `std`, `var`, and `chain`
  variables. Before, a `None` among other values was an error.
- Refuse a dimension that is not finite, such as `#inf` or `1e400`.
- Refuse hexadecimal numbers, `inf`, and `nan` in dimensions and colours
  that are strings.
- Skip the byte order marks at the start of the data and of its lines.
- Say in the error when the data are UTF-16.
- Keep the last `mintailrows` rows of a group on the page of its summary.
- Apply `keeptogether` and `minrows` to a group that prints no title too.
- Print the last summary of each group when groups are nested.
- Cut a detail band that is too tall for a page at the position
  where it starts.
- Try a band that is too tall for its page on the next page,
  where the header can be smaller.
- Put a title or a summary that overflows at the top of an empty page
  or column.
- Measure the room for a band across columns below the column headers.
- Do not eject for a `require` from an empty page or column.
- Do not test the `eject` nodes of a band that `printwhen` suppresses.
- In the `when` of an `eject` node, read `VERTICAL_POSITION`
  and `VERTICAL_SPACE` at the position where the band starts.
- Test the `eject` nodes of a `swapfooter` summary. Before, they had no effect.
- Report a `swapheader` title or a `swapfooter` summary that is taller
  than a page as an overflow.
- Put the column footers above a `swapfooter` summary.
- In an inline subreport whose columns start below the top of the page,
  do not eject from a column that has no band in it, for `keeptogether`
  or `require`.
- In the columns of an inline subreport, do not move a group or a band
  to a column that has no more room than the column before it.
- Update dependencies.

## [0.2.0] - 2026-11-08

- Adopt documentation and validation templates from the Python project.
- Align the output with the Python implementation where possible.
- Update dependencies.

## [0.1.0] - 2026-09-05

First release.

### Engine

- Banded report engine with `title`, `summary`, `header`, `footer`,
  and `detail` bands.
- Group scoping, keep-together, orphan/widow control, balanced columns.
- Deferred evaluation, so the first page can print the final page count.
- Running variables with twelve `calc` modes for data aggregation.

### Templates and data

- [KDL](https://kdl.dev) v2 templates.
- JSON or NDJSON input, with field types declared in the template.
- Sandboxed [Starlark](https://github.com/bazelbuild/starlark) expressions:
  no imports, no filesystem, no network.
- Typed report parameters, with defaults and default expressions.
- Two kinds of subreports: an inline `embedded` block with its own records,
  and a `template=` reference to a separate file that paginates onto pages
  of its own geometry.
- Embedded and referenced images, with relative paths in printouts.
- One- and two-dimensional barcodes, including QR, Aztec, Code 128.

### Printout and renderer

- Printout: a renderer-neutral, absolutely-positioned, archive-friendly document.
- Same printout round-trips to a byte-identical PDF.
- Printout embeds images and data blobs; fonts and non-embedded images
  are relative references, so a printout and the files it points at
  move as one tree.
- PDF output with no layout decisions of its own.
- Reproducible: same template + same data + `--build-time` + `--strict-fonts`
  produce same bytes on any machine.

### Command line

- `sr build`, `sr validate`, `sr render`, `sr inspect`, `sr version`.
- Document on stdout, diagnostics on stderr, three exit codes.

### Library

- `github.com/a1s/sr` for the engine, `github.com/a1s/sr/printout` for
  the document a renderer reads, `github.com/a1s/sr/pdf` for the renderer.

### Documentation

- The template format, the expression environment, layout and pagination,
  the printout format, PDF rendering, and the command line are each specified
  in [doc/](https://github.com/a1s/sr/tree/v0.1.0/doc).
- Two worked examples, [sakila](https://github.com/a1s/sr/tree/v0.1.0/example/sakila)
  and [invoices](https://github.com/a1s/sr/tree/v0.1.0/example/invoices),
  which between them use every node in the format and all twelve `calc` modes.
