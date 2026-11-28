import type { Chat, Circle, Contact, Me, Task } from '../api'
import { TasksView } from './TasksView'

// FocusTasks is the Tasks list scoped to one circle, inside Focus mode.
// A click opens the task on the Tasks page (onOpenTask), so Focus mode keeps
// its own small layout.
export function FocusTasks({
  circleId,
  tasks,
  circles,
  chats,
  contacts,
  me,
  nameMap,
  onOpenTask,
  onOpenChat,
  onChanged,
}: {
  circleId: number
  tasks: Task[]
  circles: Circle[]
  chats: Chat[]
  contacts: Contact[]
  me: Me | null
  nameMap: Map<string, string>
  onOpenTask: (id: number) => void
  onOpenChat: (jid: string, draft?: string) => void
  onChanged: () => void
}) {
  return (
    <TasksView
      selection={{ kind: 'circle', id: circleId }}
      tasks={tasks}
      loaded
      counts={null}
      circles={circles}
      chats={chats}
      contacts={contacts}
      nameMap={nameMap}
      me={me}
      version={0}
      selectedTask={null}
      onSelectTask={(id) => id != null && onOpenTask(id)}
      onChanged={onChanged}
      onOpenChat={onOpenChat}
      onOpenMessage={(jid) => onOpenChat(jid)}
    />
  )
}
