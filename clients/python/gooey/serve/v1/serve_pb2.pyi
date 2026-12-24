from gooey.control.v1 import types_pb2 as _types_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class OpKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    OP_KIND_UNSPECIFIED: _ClassVar[OpKind]
    OP_KIND_INSERT: _ClassVar[OpKind]
    OP_KIND_REMOVE: _ClassVar[OpKind]
    OP_KIND_MOVE: _ClassVar[OpKind]
    OP_KIND_UPDATE: _ClassVar[OpKind]
OP_KIND_UNSPECIFIED: OpKind
OP_KIND_INSERT: OpKind
OP_KIND_REMOVE: OpKind
OP_KIND_MOVE: OpKind
OP_KIND_UPDATE: OpKind

class Hello(_message.Message):
    __slots__ = ("client", "role_set_version", "capabilities")
    CLIENT_FIELD_NUMBER: _ClassVar[int]
    ROLE_SET_VERSION_FIELD_NUMBER: _ClassVar[int]
    CAPABILITIES_FIELD_NUMBER: _ClassVar[int]
    client: str
    role_set_version: int
    capabilities: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, client: _Optional[str] = ..., role_set_version: _Optional[int] = ..., capabilities: _Optional[_Iterable[str]] = ...) -> None: ...

class OpenRequest(_message.Message):
    __slots__ = ("surface_id", "hello")
    SURFACE_ID_FIELD_NUMBER: _ClassVar[int]
    HELLO_FIELD_NUMBER: _ClassVar[int]
    surface_id: str
    hello: Hello
    def __init__(self, surface_id: _Optional[str] = ..., hello: _Optional[_Union[Hello, _Mapping]] = ...) -> None: ...

class OpenResponse(_message.Message):
    __slots__ = ("session_id", "snapshot")
    SESSION_ID_FIELD_NUMBER: _ClassVar[int]
    SNAPSHOT_FIELD_NUMBER: _ClassVar[int]
    session_id: str
    snapshot: Snapshot
    def __init__(self, session_id: _Optional[str] = ..., snapshot: _Optional[_Union[Snapshot, _Mapping]] = ...) -> None: ...

class Surface(_message.Message):
    __slots__ = ("id", "kind", "version")
    ID_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    id: str
    kind: str
    version: int
    def __init__(self, id: _Optional[str] = ..., kind: _Optional[str] = ..., version: _Optional[int] = ...) -> None: ...

class States(_message.Message):
    __slots__ = ("disabled", "checked", "selected", "busy", "invalid")
    DISABLED_FIELD_NUMBER: _ClassVar[int]
    CHECKED_FIELD_NUMBER: _ClassVar[int]
    SELECTED_FIELD_NUMBER: _ClassVar[int]
    BUSY_FIELD_NUMBER: _ClassVar[int]
    INVALID_FIELD_NUMBER: _ClassVar[int]
    disabled: bool
    checked: bool
    selected: bool
    busy: bool
    invalid: str
    def __init__(self, disabled: _Optional[bool] = ..., checked: _Optional[bool] = ..., selected: _Optional[bool] = ..., busy: _Optional[bool] = ..., invalid: _Optional[str] = ...) -> None: ...

class Action(_message.Message):
    __slots__ = ("kind", "name")
    KIND_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    kind: str
    name: str
    def __init__(self, kind: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class Node(_message.Message):
    __slots__ = ("id", "role", "name", "value", "states", "hints", "actions", "style", "children")
    class HintsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: _types_pb2.TypedValue
        def __init__(self, key: _Optional[str] = ..., value: _Optional[_Union[_types_pb2.TypedValue, _Mapping]] = ...) -> None: ...
    ID_FIELD_NUMBER: _ClassVar[int]
    ROLE_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    STATES_FIELD_NUMBER: _ClassVar[int]
    HINTS_FIELD_NUMBER: _ClassVar[int]
    ACTIONS_FIELD_NUMBER: _ClassVar[int]
    STYLE_FIELD_NUMBER: _ClassVar[int]
    CHILDREN_FIELD_NUMBER: _ClassVar[int]
    id: str
    role: str
    name: str
    value: _types_pb2.TypedValue
    states: States
    hints: _containers.MessageMap[str, _types_pb2.TypedValue]
    actions: _containers.RepeatedCompositeFieldContainer[Action]
    style: str
    children: _containers.RepeatedCompositeFieldContainer[Node]
    def __init__(self, id: _Optional[str] = ..., role: _Optional[str] = ..., name: _Optional[str] = ..., value: _Optional[_Union[_types_pb2.TypedValue, _Mapping]] = ..., states: _Optional[_Union[States, _Mapping]] = ..., hints: _Optional[_Mapping[str, _types_pb2.TypedValue]] = ..., actions: _Optional[_Iterable[_Union[Action, _Mapping]]] = ..., style: _Optional[str] = ..., children: _Optional[_Iterable[_Union[Node, _Mapping]]] = ...) -> None: ...

class Snapshot(_message.Message):
    __slots__ = ("surface", "node", "revision", "requests")
    SURFACE_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    REQUESTS_FIELD_NUMBER: _ClassVar[int]
    surface: Surface
    node: Node
    revision: int
    requests: _containers.RepeatedCompositeFieldContainer[CapabilityRequest]
    def __init__(self, surface: _Optional[_Union[Surface, _Mapping]] = ..., node: _Optional[_Union[Node, _Mapping]] = ..., revision: _Optional[int] = ..., requests: _Optional[_Iterable[_Union[CapabilityRequest, _Mapping]]] = ...) -> None: ...

class HintSet(_message.Message):
    __slots__ = ("values",)
    class ValuesEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: _types_pb2.TypedValue
        def __init__(self, key: _Optional[str] = ..., value: _Optional[_Union[_types_pb2.TypedValue, _Mapping]] = ...) -> None: ...
    VALUES_FIELD_NUMBER: _ClassVar[int]
    values: _containers.MessageMap[str, _types_pb2.TypedValue]
    def __init__(self, values: _Optional[_Mapping[str, _types_pb2.TypedValue]] = ...) -> None: ...

class ActionSet(_message.Message):
    __slots__ = ("actions",)
    ACTIONS_FIELD_NUMBER: _ClassVar[int]
    actions: _containers.RepeatedCompositeFieldContainer[Action]
    def __init__(self, actions: _Optional[_Iterable[_Union[Action, _Mapping]]] = ...) -> None: ...

class NodeFields(_message.Message):
    __slots__ = ("name", "value", "states", "hints", "actions", "style")
    NAME_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    STATES_FIELD_NUMBER: _ClassVar[int]
    HINTS_FIELD_NUMBER: _ClassVar[int]
    ACTIONS_FIELD_NUMBER: _ClassVar[int]
    STYLE_FIELD_NUMBER: _ClassVar[int]
    name: str
    value: _types_pb2.TypedValue
    states: States
    hints: HintSet
    actions: ActionSet
    style: str
    def __init__(self, name: _Optional[str] = ..., value: _Optional[_Union[_types_pb2.TypedValue, _Mapping]] = ..., states: _Optional[_Union[States, _Mapping]] = ..., hints: _Optional[_Union[HintSet, _Mapping]] = ..., actions: _Optional[_Union[ActionSet, _Mapping]] = ..., style: _Optional[str] = ...) -> None: ...

class Op(_message.Message):
    __slots__ = ("op", "id", "parent", "index", "node", "fields")
    OP_FIELD_NUMBER: _ClassVar[int]
    ID_FIELD_NUMBER: _ClassVar[int]
    PARENT_FIELD_NUMBER: _ClassVar[int]
    INDEX_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    FIELDS_FIELD_NUMBER: _ClassVar[int]
    op: OpKind
    id: str
    parent: str
    index: int
    node: Node
    fields: NodeFields
    def __init__(self, op: _Optional[_Union[OpKind, str]] = ..., id: _Optional[str] = ..., parent: _Optional[str] = ..., index: _Optional[int] = ..., node: _Optional[_Union[Node, _Mapping]] = ..., fields: _Optional[_Union[NodeFields, _Mapping]] = ...) -> None: ...

class CapabilityRequest(_message.Message):
    __slots__ = ("request_id", "capability", "fn", "node_id", "args")
    REQUEST_ID_FIELD_NUMBER: _ClassVar[int]
    CAPABILITY_FIELD_NUMBER: _ClassVar[int]
    FN_FIELD_NUMBER: _ClassVar[int]
    NODE_ID_FIELD_NUMBER: _ClassVar[int]
    ARGS_FIELD_NUMBER: _ClassVar[int]
    request_id: str
    capability: str
    fn: str
    node_id: str
    args: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, request_id: _Optional[str] = ..., capability: _Optional[str] = ..., fn: _Optional[str] = ..., node_id: _Optional[str] = ..., args: _Optional[_Iterable[str]] = ...) -> None: ...

class CapabilityResult(_message.Message):
    __slots__ = ("request_id", "value")
    REQUEST_ID_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    request_id: str
    value: str
    def __init__(self, request_id: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...

class Diff(_message.Message):
    __slots__ = ("surface_id", "from_revision", "to_revision", "ops", "requests")
    SURFACE_ID_FIELD_NUMBER: _ClassVar[int]
    FROM_REVISION_FIELD_NUMBER: _ClassVar[int]
    TO_REVISION_FIELD_NUMBER: _ClassVar[int]
    OPS_FIELD_NUMBER: _ClassVar[int]
    REQUESTS_FIELD_NUMBER: _ClassVar[int]
    surface_id: str
    from_revision: int
    to_revision: int
    ops: _containers.RepeatedCompositeFieldContainer[Op]
    requests: _containers.RepeatedCompositeFieldContainer[CapabilityRequest]
    def __init__(self, surface_id: _Optional[str] = ..., from_revision: _Optional[int] = ..., to_revision: _Optional[int] = ..., ops: _Optional[_Iterable[_Union[Op, _Mapping]]] = ..., requests: _Optional[_Iterable[_Union[CapabilityRequest, _Mapping]]] = ...) -> None: ...

class GetRequest(_message.Message):
    __slots__ = ("session_id", "since_revision")
    SESSION_ID_FIELD_NUMBER: _ClassVar[int]
    SINCE_REVISION_FIELD_NUMBER: _ClassVar[int]
    session_id: str
    since_revision: int
    def __init__(self, session_id: _Optional[str] = ..., since_revision: _Optional[int] = ...) -> None: ...

class GetResponse(_message.Message):
    __slots__ = ("snapshot", "diff")
    SNAPSHOT_FIELD_NUMBER: _ClassVar[int]
    DIFF_FIELD_NUMBER: _ClassVar[int]
    snapshot: Snapshot
    diff: Diff
    def __init__(self, snapshot: _Optional[_Union[Snapshot, _Mapping]] = ..., diff: _Optional[_Union[Diff, _Mapping]] = ...) -> None: ...

class Dismissed(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ActRequest(_message.Message):
    __slots__ = ("session_id", "act")
    SESSION_ID_FIELD_NUMBER: _ClassVar[int]
    ACT_FIELD_NUMBER: _ClassVar[int]
    session_id: str
    act: Act
    def __init__(self, session_id: _Optional[str] = ..., act: _Optional[_Union[Act, _Mapping]] = ...) -> None: ...

class Act(_message.Message):
    __slots__ = ("surface_id", "revision_seen", "node_id", "invoke", "set_value", "capability_result", "dismissed")
    SURFACE_ID_FIELD_NUMBER: _ClassVar[int]
    REVISION_SEEN_FIELD_NUMBER: _ClassVar[int]
    NODE_ID_FIELD_NUMBER: _ClassVar[int]
    INVOKE_FIELD_NUMBER: _ClassVar[int]
    SET_VALUE_FIELD_NUMBER: _ClassVar[int]
    CAPABILITY_RESULT_FIELD_NUMBER: _ClassVar[int]
    DISMISSED_FIELD_NUMBER: _ClassVar[int]
    surface_id: str
    revision_seen: int
    node_id: str
    invoke: str
    set_value: str
    capability_result: CapabilityResult
    dismissed: Dismissed
    def __init__(self, surface_id: _Optional[str] = ..., revision_seen: _Optional[int] = ..., node_id: _Optional[str] = ..., invoke: _Optional[str] = ..., set_value: _Optional[str] = ..., capability_result: _Optional[_Union[CapabilityResult, _Mapping]] = ..., dismissed: _Optional[_Union[Dismissed, _Mapping]] = ...) -> None: ...

class ActResponse(_message.Message):
    __slots__ = ("diff", "stale_snapshot")
    DIFF_FIELD_NUMBER: _ClassVar[int]
    STALE_SNAPSHOT_FIELD_NUMBER: _ClassVar[int]
    diff: Diff
    stale_snapshot: Snapshot
    def __init__(self, diff: _Optional[_Union[Diff, _Mapping]] = ..., stale_snapshot: _Optional[_Union[Snapshot, _Mapping]] = ...) -> None: ...
