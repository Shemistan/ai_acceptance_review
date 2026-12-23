require('fs').writeFileSync('executed', 'unexpected')
throw Error("must not load")
