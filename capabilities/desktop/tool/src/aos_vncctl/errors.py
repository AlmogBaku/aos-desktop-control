EXIT_OK, EXIT_USAGE, EXIT_REFUSED = 0, 2, 3


class VncctlError(Exception):
    def __init__(self, code: int, msg: str):
        super().__init__(msg)
        self.code = code


def usage(msg): return VncctlError(EXIT_USAGE, msg)
def refused(msg): return VncctlError(EXIT_REFUSED, msg)
