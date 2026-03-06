// main.go — ryf: una shell básica en Go
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	history := []string{}
	reader := bufio.NewReader(os.Stdin)

	for {
		// Prompt (nombre + cwd)
		cwd, _ := os.Getwd()
		fmt.Printf("ryf:%s$ ", filepath.Base(cwd))

		line, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				fmt.Println()
				return
			}
			fmt.Fprintln(os.Stderr, "error leyendo entrada:", err)
			continue
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		history = append(history, line)

		// Soporte para comando histórico simple: !n o !! (opcional)
		if strings.HasPrefix(line, "!!") {
			if len(history) >= 2 {
				line = history[len(history)-2] // la última antes de !!
				fmt.Println(line)
			} else {
				fmt.Println("no hay historial")
				continue
			}
		} else if strings.HasPrefix(line, "!") {
			// !N -> índice 1-based
			nStr := strings.TrimPrefix(line, "!")
			var n int
			_, err := fmt.Sscanf(nStr, "%d", &n)
			if err == nil && n > 0 && n <= len(history) {
				line = history[n-1]
				fmt.Println(line)
			}
		}

		// Check background (& at end)
		bg := false
		if strings.HasSuffix(line, "&") {
			bg = true
			line = strings.TrimSpace(strings.TrimSuffix(line, "&"))
		}

		// Parse pipeline: split por |
		segments := splitByPipe(line)
		if len(segments) == 0 {
			continue
		}

		// Built-in rápido: si es una sola parte y builtin (cd, exit, history)
		if len(segments) == 1 {
			args, inFile, outFile, appendOut := parseRedirections(segments[0])
			if len(args) == 0 {
				continue
			}
			switch args[0] {
			case "exit":
				os.Exit(0)
			case "cd":
				target := ""
				if len(args) >= 2 {
					target = args[1]
				} else {
					target = os.Getenv("HOME")
				}
				if err := os.Chdir(expandPath(target)); err != nil {
					fmt.Fprintln(os.Stderr, "cd:", err)
				}
				continue
			case "history":
				for i, cmd := range history {
					fmt.Printf("%d\t%s\n", i+1, cmd)
				}
				continue
			}
			// Si no es builtin, ejecutar (posible redirección simple)
			err := runSingleCommand(args, inFile, outFile, appendOut, bg)
			if err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
			}
			continue
		}

		// Si hay pipeline (>=2)
		err = runPipeline(segments, bg)
		if err != nil {
			fmt.Fprintln(os.Stderr, "pipeline error:", err)
		}
	}
}

// splitByPipe separa respetando pipes (muy simple, no maneja quotes).
func splitByPipe(line string) []string {
	parts := strings.Split(line, "|")
	out := []string{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// parseRedirections detecta <, > y >> en una sola parte (muy simple).
func parseRedirections(segment string) (args []string, inFile, outFile string, appendOut bool) {
	// dividir por espacios respetando que esto es básico (no maneja comillas).
	tokens := strings.Fields(segment)
	var cleaned []string
	i := 0
	for i < len(tokens) {
		t := tokens[i]
		if t == "<" && i+1 < len(tokens) {
			inFile = tokens[i+1]
			i += 2
		} else if t == ">" && i+1 < len(tokens) {
			outFile = tokens[i+1]
			appendOut = false
			i += 2
		} else if t == ">>" && i+1 < len(tokens) {
			outFile = tokens[i+1]
			appendOut = true
			i += 2
		} else if strings.HasPrefix(t, "<") && len(t) > 1 {
			inFile = t[1:]
			i++
		} else if strings.HasPrefix(t, ">>") && len(t) > 2 {
			outFile = t[2:]
			appendOut = true
			i++
		} else if strings.HasPrefix(t, ">") && len(t) > 1 {
			outFile = t[1:]
			appendOut = false
			i++
		} else {
			cleaned = append(cleaned, t)
			i++
		}
	}
	return cleaned, inFile, outFile, appendOut
}

// runSingleCommand ejecuta un comando sin pipes, con redirecciones opcionales.
func runSingleCommand(args []string, inFile, outFile string, appendOut, bg bool) error {
	if len(args) == 0 {
		return nil
	}
	cmd := exec.Command(args[0], args[1:]...)

	// stdin
	if inFile != "" {
		f, err := os.Open(expandPath(inFile))
		if err != nil {
			return err
		}
		defer f.Close()
		cmd.Stdin = f
	} else {
		cmd.Stdin = os.Stdin
	}

	// stdout
	if outFile != "" {
		flags := os.O_CREATE | os.O_WRONLY
		if appendOut {
			flags |= os.O_APPEND
		} else {
			flags |= os.O_TRUNC
		}
		f, err := os.OpenFile(expandPath(outFile), flags, 0644)
		if err != nil {
			return err
		}
		defer f.Close()
		cmd.Stdout = f
		cmd.Stderr = f // enviar stderr al mismo archivo para simplicidad
	} else {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}

	if bg {
		// Background: start sin esperar
		if err := cmd.Start(); err != nil {
			return err
		}
		fmt.Printf("[bg] %d\n", cmd.Process.Pid)
		return nil
	} else {
		return cmd.Run()
	}
}

// runPipeline ejecuta múltiples segmentos conectados por pipes.
// Cada segmento puede contener redirecciones (solo en extremos por simplicidad).
func runPipeline(segments []string, bg bool) error {
	n := len(segments)
	cmds := make([]*exec.Cmd, 0, n)
	inFiles := make([]string, n)
	outFiles := make([]string, n)
	appendOut := make([]bool, n)

	for i, seg := range segments {
		args, inF, outF, app := parseRedirections(seg)
		if len(args) == 0 {
			return fmt.Errorf("segmento vacío")
		}
		cmds = append(cmds, exec.Command(args[0], args[1:]...))
		inFiles[i] = inF
		outFiles[i] = outF
		appendOut[i] = app
	}

	// conectar pipes
	var prevOut io.ReadCloser
	for i, cmd := range cmds {
		// stdin
		if inFiles[i] != "" {
			f, err := os.Open(expandPath(inFiles[i]))
			if err != nil {
				return err
			}
			cmd.Stdin = f
		} else if prevOut != nil {
			cmd.Stdin = prevOut
		} else {
			cmd.Stdin = os.Stdin
		}

		// stdout
		// si no es el último, crear pipe para el siguiente
		if i < len(cmds)-1 {
			pr, pw := io.Pipe()
			cmd.Stdout = pw
			cmd.Stderr = os.Stderr
			// el siguiente debe leer de pr
			prevOut = pr
			// importante: cerrar pw después de ejecutar el comando
			defer pw.Close()
		} else {
			// último: soportar redirección a archivo o stdout
			if outFiles[i] != "" {
				flags := os.O_CREATE | os.O_WRONLY
				if appendOut[i] {
					flags |= os.O_APPEND
				} else {
					flags |= os.O_TRUNC
				}
				f, err := os.OpenFile(expandPath(outFiles[i]), flags, 0644)
				if err != nil {
					return err
				}
				cmd.Stdout = f
				cmd.Stderr = f
				defer f.Close()
			} else {
				cmd.Stdout = os.Stdout
				cmd.Stderr = os.Stderr
			}
		}
	}

	// Iniciar todos los comandos
	for _, c := range cmds {
		if err := c.Start(); err != nil {
			// intentar parar los que ya arrancaron
			return err
		}
	}

	// Si background, no esperar (pero reportar PIDs)
	if bg {
		for _, c := range cmds {
			if c.Process != nil {
				fmt.Printf("[bg] %d\n", c.Process.Pid)
			}
		}
		return nil
	}

	// Esperar todos
	var lastErr error
	for _, c := range cmds {
		if err := c.Wait(); err != nil {
			// guardar el último error pero seguir esperando
			lastErr = err
		}
	}
	return lastErr
}

// expandPath maneja ~ y rutas relativas simples
func expandPath(p string) string {
	if p == "" {
		return p
	}
	if strings.HasPrefix(p, "~") {
		home := os.Getenv("HOME")
		return filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return p
}

