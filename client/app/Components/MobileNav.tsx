import LogoutIcon from '@mui/icons-material/Logout';
import PersonIcon from '@mui/icons-material/Person';
import AddIcon from '@mui/icons-material/Add';
import HomeRoundedIcon from '@mui/icons-material/HomeRounded';
import PaymentsIcon from '@mui/icons-material/Payments';
import StorefrontIcon from '@mui/icons-material/Storefront';

export default function MobileNav({ view, onHome, onTransactions, onAdd, onProfile, onLogout, onStore }: { view: string; onHome: () => void; onTransactions: () => void; onAdd: () => void; onProfile: () => void; onLogout: () => void; onStore: () => void }) {
  return <nav className="mobile-nav" aria-label="Main navigation">
    <button type="button" onClick={onLogout}><LogoutIcon /><span>Logout</span></button>
    <button type="button" className={view === 'profile' ? 'active' : ''} onClick={onProfile}><PersonIcon /><span>Profile</span></button>
    <button type="button" className="mobile-nav-add" aria-label="Add transaction" onClick={onAdd}><AddIcon /></button>
    <button type="button" className={view === 'transactions' ? 'active' : ''} onClick={onTransactions}><PaymentsIcon /><span>Transactions</span></button>
    <button type="button" className={view === 'store' ? 'active' : ''} onClick={onStore}><StorefrontIcon /><span>Store</span></button>
    <button type="button" className={view === 'dashboard' ? 'active' : ''} onClick={onHome}><HomeRoundedIcon /><span>Home</span></button>
  </nav>;
}
