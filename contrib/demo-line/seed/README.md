# tally

tally counts the words of its input.

## Usage

```sh
tally < notes.txt
```

tally reads standard input.

## Counting

A word is a run of characters with no white space in it.

## Output

tally prints the number of words, followed by a newline.

## Exit status

tally exits with 0 when it counted, 1 when it could not read its input and 2
when its arguments are wrong.

## Testing

```sh
./test
```

`./test` fails when `gofmt -l` lists a file or when `go test ./...` fails. It
needs Go and nothing else, and says so, with exit status 2, when it does not
find it. To try the command by hand, run it from this directory:
`printf 'one two three\n' | go run .` prints `3`.
