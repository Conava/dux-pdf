package redact

import "context"

// Strings returns the texts that content shows, as far as their codes are letters. A large gap counts as a space.
func Strings(content []byte) (text []byte) {
	const gap = 200
	l := &lexer{src: content}
	var args []any
	for {
		value, ok, err := l.next(0)
		if err != nil || !ok {
			return text
		}
		op, isOperator := value.(keyword)
		if !isOperator {
			if args = append(args, value); len(args) > maxOperands {
				args = nil
			}
			continue
		}
		for _, arg := range args {
			list, isList := arg.(Array)
			if !isList {
				list = Array{arg}
			}
			for _, part := range list {
				switch part := part.(type) {
				case String:
					if operators[op] == "s" || op == "TJ" || op == `"` {
						text = append(text, part...)
					}
				case float64:
					if op == "TJ" && part < -gap {
						text = append(text, ' ')
					}
				}
			}
		}
		switch op {
		case "Td", "TD", "Tm", "T*", "ET", "'":
			text = append(text, '\n')
		}
		args = args[:0]
	}
}

// Descriptions returns the texts for other programs that the content of a page and of its forms has, such as those for
// screen readers.
func Descriptions(ctx context.Context, page Page) (texts []String, err error) {
	c := &idleCheck{run: newRun(ctx, page), found: Moves{}}
	defer func() { err = c.ended(recover(), err) }()
	c.wholePage(page)
	return c.texts, nil
}

// describes notes the texts in the properties of marked content, and its tag when it isn't one of the format.
func (c *idleCheck) describes(args []any, lists Dict) {
	if c.strict {
		return
	}
	if tag := args[0].(Name); neutralTag(tag) != tag {
		c.texts = append(c.texts, String(tag))
	}
	if len(args) < 2 {
		return
	}
	properties := args[1]
	if name, ok := properties.(Name); ok {
		list, _ := get[Dict](c.run, lists["Properties"])
		properties = list[name]
	}
	d := c.dict(properties)
	for _, key := range sortedKeys(d) {
		if text, ok := get[String](c.run, d[key]); ok {
			c.texts = append(c.texts, text)
		}
	}
}
