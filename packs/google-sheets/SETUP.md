# Setting up Sheets

The connector wires Sheets into the yard as the declared source
`google-sheets`: a spreadsheet's title and tabs read, a range's values
read, rows appended after a range's table, and a range's values
overwritten. Each call goes out with a short-lived token minted from a gws
login on this machine, so no new copy of a secret is stored anywhere. The
login, the account, the mint and calling as a user are the five google
connectors' shared setup, said once in `yardr docs google`.

1. **The gws login.** It needs the Sheets scope,
   `https://www.googleapis.com/auth/spreadsheets`, else the calls come
   back 403. The shared login instructions in `yardr docs google` start
   from a machine with no gws, and show how to check and add the `sheets`
   service while keeping the other applied connectors' scopes. The Sheets
   API must also be on in the login's Google Cloud project: where it was
   set up before Sheets was a connector it may not be, and the first call
   then comes back 403 with Google's own words and the address that turns
   it on.
2. **The setup card.** One run card carries the connector's whole setup:
   the connector, the account and a preset's grants. Have a crew member
   ask for it, and approve it, in footplate or in `yardr chat`
   (`ctrl+o`); a person sets up the connectors they want, one card each:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Set up Sheets for the yardmaster?
   C: The yardmaster reads spreadsheets' tabs and values to work beads.
   R: connector setup google-sheets --crew yardmaster --preset read --account new
   ASK
   ```
   The card shows the connector's declarations whole with their mint,
   where the account comes from (step 3) and what the preset grants
   (step 5). Another preset is asked on another card: decline this one
   with why, and the crew member asks again.
   By hand it is the operator's to type, as one command
   (`yardr connector setup google-sheets --crew yardmaster --preset read
   --account new`) or step by step, starting with the connector:
   ```sh
   yardr connector apply google-sheets
   # applied connector google-sheets to the yard: 1 created, 0 changed, 0 unchanged
   # source google-sheets is declared: 4 calls under https://sheets.googleapis.com (yardr source show google-sheets)
   ```
3. **The account.** The yard's Google account for `google-sheets` is
   given once, on the first Google connector set up: `--account new`,
   then its secret card (`yardr bead ask <bead> - --secret google-sheets`). Each
   later connector takes it from the source that holds it,
   `--account <source>`, as described in `yardr docs google`
   (step 3).
4. **The mint.** Nothing to type: the connector brings `google-mint`
   beside its declaration, and applying it (step 2) copies it for
   `google-sheets`, its sha256 on the card. What it needs and refuses,
   and how a mint of the operator's own replaces it, are in
   `yardr docs google`.
5. **The grants.** A connector of kind source asks none at import, so what
   a crew member may call is named on the setup card as one preset (`--preset`).
   The connector's presets, as `yardr connector show google-sheets` prints
   them numbered:
   1. `read`: every read call — a spreadsheet's title and tabs, and a
      range's values — and it covers any read call the source is later
      given; changes nothing.
   2. `append`: every read call, and `append`: rows added below a
      table; no cell already there is overwritten.
   3. `everything`: every read call, `append` and `write`: rows added,
      and the cells of a range overwritten with the values given.
   A grantee who comes later gets one preset grant card:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Let the reviewers read Sheets
   C: The reviewers read spreadsheets to check a bead's work; the card names each call it covers.
   R: source grant google-sheets --preset read --group reviewers
   ASK
   ```
   By hand they are the operator's to type:
   ```sh
   yardr source grant google-sheets read --crew yardmaster
   yardr source grant google-sheets append --crew yardmaster
   yardr source grant google-sheets write --crew yardmaster
   ```
   As ada, the same grants with `--as ada`, on cards addressed to
   ada and approved by ada alone: the shared card is in
   `yardr docs google` ("Calling as a user"), one card per grant, with
   `read`, `append` and `write` from above. There is no typed way beside
   these: a grant `as` ada is ada's to give.
   `yardr source show google-sheets` lists each call with its kind
   and who may make it, plain and `as` each user.
6. **Check it.** The source names no check call, since every call needs
   a spreadsheet's id, so the check looks the credential over and sends
   nothing:
   ```sh
   yardr source check google-sheets
   # google-sheets: credential: GOOGLE_ACCOUNT is set in ~/.yardr/sources/google.env, minted with ~/.yardr/sources/google-sheets/google-mint
   # google-sheets: its file names no check call (check: <a read call without parameters>), so nothing was sent
   ```
7. **Try it.** As the operator, who may make any call, on a spreadsheet
   of your own to spare: this connector makes none, so make one in
   Sheets and take its id from its address, the run of letters, digits,
   `-` and `_` after `/d/`. Its title and tabs, then a range's values:
   ```sh
   yardr call google-sheets spreadsheet id=<the spreadsheet's id>
   yardr call google-sheets values id=<the spreadsheet's id> range='Sheet1!A1:C10'
   ```
   A range is in A1 notation: a tab and its cells, a tab alone for all
   of it, or cells alone for the first tab. `Sheet1` is what a new
   spreadsheet's first tab is called in English: use the tab's own name.
   A tab name with a space or a
   `!` in it stands in single quotes inside the range, and at a shell the
   `!` must stay out of double quotes, where it starts a history
   expansion: write the word in two pieces,
   `range="'My tab'"'!A1:C10'`.
   An answer over 256 KB is refused and not cut, so ask for fewer cells.
   Each cell comes back as the sheet shows it, text, with the empty cells
   after the last filled one in a row left out: a formula answers its
   result, never the formula.
   Rows are appended below a table Sheets finds in the range: a tab alone
   looks at all its data and the rows go after the last row that has any,
   and cells such as `'My tab'!A1:C1` look for the block of data that
   begins there. The rows are inserted, so what stands below them moves
   down and no cell is written over. The values are one JSON array of
   rows, each an array of texts, at most 1000 rows of 50 cells; a number,
   `true` or `null` is refused, since every cell is text:
   ```sh
   yardr call google-sheets append id=<the spreadsheet's id> range=Sheet1 values='[["Bread","1.20"],["Milk","0.95"]]'
   ```
   A write puts the values into the range from its first cell and
   replaces those cells alone: what was there is replaced, an empty text
   empties its cell, and a range larger than the values leaves its other
   cells as they are. Values that run past the range's edge are refused
   whole, in Google's words, and nothing is written:
   ```sh
   yardr call google-sheets write id=<the spreadsheet's id> range='Sheet1!A1:B2' values='[["Item","CHF"],["Bread","1.20"]]'
   ```
   Both store the text as it is given (`RAW`): `"=SUM(A1:A3)"` stays
   those characters, and a number written is text, not a number, so a
   formula over it does not add it. No call makes a sheet fetch from
   outside, so an agent cannot make one with an `IMPORTXML` it wrote.

Calling as a user — the yard reading another person's spreadsheets with
their own credential — is the shared setup too: `yardr docs google` has
it.

What is not there, on purpose: making or deleting a spreadsheet, and
adding, renaming or deleting a tab; formatting; formulas, and any value
that is not text; several ranges in one call; reading past the first
answer; and no call the connector does not list. The yard's source format
cannot express what is not listed, and the connector does not change
yardr.
