Say no input and exit with status 1 when there is none

When there is nothing to read at all, because standard input is empty, tally prints a count of `0`. Make it print `tally: no input` on standard error instead, print nothing on standard output, and exit with status 1. Input that holds only white space, such as a single newline, is still input and still counts `0`.

See it work:

```sh
printf '' | go run .
echo $?
```

prints `tally: no input` (`go run` adds an `exit status 1` line of its own) and then `1`, while `printf '\n' | go run .` still prints `0`. Add a test; `./test` must still pass.
